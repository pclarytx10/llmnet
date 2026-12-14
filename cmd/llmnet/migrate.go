package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/store"
)

// cmdMigrate moves a standard-mode store into higher security. Nothing in the
// old store is taken on trust: it was writable by anything running as the
// user. Each model is looked up in the signed catalog, verified and approved
// like a new install, and only its bytes come from the old files. The old
// store is left as it is.
func cmdMigrate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	from := fs.String("from", "", "the old store (default: your standard-mode store)")
	fs.Parse(args)
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: llmnet migrate [--from DIR]")
	}
	root := *from
	if root == "" {
		if !store.SystemInstalled() {
			return errors.New("higher-security mode isn't set up; run `llmnet setup --system` first")
		}
		var err error
		if root, err = store.UserRoot(); err != nil {
			return err
		}
	}
	old := &store.Store{Root: root}
	models, err := old.List()
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("there is no store at %s", root)
	} else if err != nil {
		return err
	}
	c, err := catalog.Open()
	if err != nil {
		return err
	}
	moved, left := 0, 0
	err = withDaemon(func(d pb.DaemonClient) error {
		for _, m := range models {
			fmt.Fprintf(os.Stderr, "\n%s\n", m.ModelID)
			err := migrateModel(ctx, d, c, old, m.ModelID)
			switch {
			case err == nil:
				moved++
				continue
			case status.Code(err) == codes.Unavailable, ctx.Err() != nil:
				return err
			case status.Code(err) == codes.ResourceExhausted:
				return fmt.Errorf("%s; run migrate again later", status.Convert(err).Message())
			}
			left++
			fmt.Fprintf(os.Stderr, "not moved: %s\n", status.Convert(err).Message())
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "\n%d in the new store, %d not moved. The old store is still at %s; delete it yourself once you're satisfied.\n", moved, left, root)
	fmt.Fprintln(os.Stderr, "Blocks, added witnesses and policy are not carried over: a person with sudo sets those for the new mode.")
	if left > 0 {
		os.Exit(3)
	}
	return nil
}

func migrateModel(ctx context.Context, d pb.DaemonClient, c *catalog.Client, old *store.Store, id string) error {
	// The receipt only says which model to ask for.
	manifest, torrent, _, err := c.Prepare(ctx, id)
	if err != nil {
		return err
	}
	j, err := d.RequestInstall(ctx, &pb.RequestInstallRequest{Manifest: manifest, Torrent: torrent, LocalFiles: true})
	if status.Code(err) == codes.AlreadyExists {
		fmt.Fprintln(os.Stderr, "already in the new store")
		return nil
	} else if err != nil {
		return err
	}
	if j.State == pb.Job_STATE_PENDING_APPROVAL {
		fmt.Fprintf(os.Stderr, "%s: waiting for approval, code %s: run `%s`\n", j.Name, j.Code, daemonapi.ApproveCommand(j.Id))
		if j, err = poll(ctx, d, j.Id, func(j *pb.Job) bool { return j.State != pb.Job_STATE_PENDING_APPROVAL }); err != nil {
			return err
		}
	}
	if j.State == pb.Job_STATE_DOWNLOADING {
		if !j.LocalFiles {
			return errors.New("another request is already downloading it")
		}
		fmt.Fprintln(os.Stderr, "approved; copying")
		if err := upload(ctx, d, old, j); err != nil {
			return err
		}
	}
	j, err = poll(ctx, d, j.Id, func(j *pb.Job) bool {
		return j.State != pb.Job_STATE_DOWNLOADING && j.State != pb.Job_STATE_INSTALLING
	})
	switch {
	case err != nil:
		return err
	case j.State != pb.Job_STATE_INSTALLED:
		return fmt.Errorf("the request ended as %s %s", j.State, j.Error)
	}
	fmt.Fprintln(os.Stderr, "moved")
	return nil
}

func poll(ctx context.Context, d pb.DaemonClient, id string, done func(*pb.Job) bool) (*pb.Job, error) {
	for {
		j, err := d.GetJob(ctx, &pb.GetJobRequest{JobId: id})
		if err != nil || done(j) {
			return j, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// upload sends a model's files from the old store. The daemon takes only the
// signed file names, and hashes what arrives.
func upload(ctx context.Context, d pb.DaemonClient, old *store.Store, j *pb.Job) error {
	dir, r, err := old.Path(j.ModelId)
	if err != nil {
		return err
	}
	stream, err := d.Upload(ctx)
	if err != nil {
		return err
	}
	// A send fails with a bare EOF once the daemon has refused; the reply says why.
	send := func(m *pb.UploadRequest) error {
		if err := stream.Send(m); err != nil {
			if _, rerr := stream.CloseAndRecv(); rerr != nil {
				return rerr
			}
			return err
		}
		return nil
	}
	buf := make([]byte, 1<<20)
	for _, f := range r.Files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return errors.New("the old receipt names a file outside the model")
		}
		in, err := os.Open(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil {
			return err
		}
		// An empty file still has to be named, so send at least once.
		for first := true; ; first = false {
			n, err := in.Read(buf)
			if n > 0 || first && errors.Is(err, io.EOF) {
				if serr := send(&pb.UploadRequest{JobId: j.Id, Path: f.Path, Data: buf[:n]}); serr != nil {
					in.Close()
					return serr
				}
			}
			if errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				in.Close()
				return err
			}
		}
		in.Close()
	}
	_, err = stream.CloseAndRecv()
	return err
}
