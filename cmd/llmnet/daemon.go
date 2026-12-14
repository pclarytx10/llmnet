package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/pclarytx10/llmnet/internal/authz"
	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/daemon"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/netcheck"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
	"github.com/pclarytx10/llmnet/internal/window"
)

func cmdDaemon(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	system := fs.Bool("system", false, "higher-security mode: run as the llmnet user (see llmnet setup --system)")
	ask := fs.Bool("window", window.Supported, "standard mode on macOS: ask about each request in a window")
	fs.Parse(args)
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM) // how systemd and launchd stop it
	defer stop()
	root, config, socket := "", "", ""
	var err error
	serve := daemonapi.Serve
	if *system {
		if !store.SystemInstalled() || os.Geteuid() == 0 {
			return fmt.Errorf("--system runs as the llmnet user that `llmnet setup --system` creates, not as root")
		}
		syscall.Umask(0o022) // users read the installed models
		root, config, socket = store.SystemRoot, store.SystemConfig, daemonapi.SystemSocket()
		serve = daemonapi.ServeSystem
	} else {
		if store.SystemInstalled() {
			return fmt.Errorf("this machine is set up in higher-security mode; its daemon is already a system service")
		}
		if root, err = store.DefaultRoot(); err != nil {
			return err
		}
		if config, err = trust.ConfigDir(); err != nil {
			return err
		}
		if socket, err = daemonapi.DefaultSocket(); err != nil {
			return err
		}
	}
	s, err := store.Open(root)
	if err != nil {
		return err
	}
	rules := func() (*trust.Rules, error) { return trust.Load(config) }
	if _, err := rules(); err != nil {
		return err // better said at start than at the first request
	}
	o := daemon.Options{StateDir: filepath.Join(s.Root, "daemon"), Store: s, Rules: rules}
	// Never in higher-security mode, where a click must not be enough.
	if *ask && window.Supported && !*system {
		o.Ask = func(ctx context.Context, j daemon.Job) (daemon.Answer, error) {
			a, err := window.Ask(ctx, j)
			switch {
			case ctx.Err() != nil:
			case err != nil:
				log.Printf("request %s: can't show the window: %v", j.Code, err)
			case a == daemon.AnswerApprove:
				log.Printf("request %s: Approve pressed in the window", j.Code)
			case a == daemon.AnswerDeny:
				log.Printf("request %s: Deny pressed in the window", j.Code)
			}
			return a, err
		}
	}
	return serve(ctx, socket, o)
}

// withDaemon runs f with a client, and turns gRPC errors into plain ones.
func withDaemon(f func(pb.DaemonClient) error) error {
	socket, err := daemonapi.DefaultSocket()
	if err != nil {
		return err
	}
	return withDaemonAt(socket, f)
}

func withDaemonAt(socket string, f func(pb.DaemonClient) error) error {
	c, closeClient, err := daemonapi.Dial(socket, daemonapi.ClientCLI)
	if err != nil {
		return err
	}
	defer closeClient()
	err = f(c)
	if st, ok := status.FromError(err); ok && err != nil {
		if st.Code() == codes.Unavailable {
			return fmt.Errorf("can't reach the daemon at %s; start it with `%s daemon`", socket, daemonapi.Command())
		}
		return fmt.Errorf("%s", st.Message())
	}
	return err
}

func printProto(m proto.Message) error {
	b, err := protojson.MarshalOptions{Multiline: true, UseProtoNames: true}.Marshal(m)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func cmdRequest(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("request", flag.ExitOnError)
	manifest := fs.String("openface-manifest", "", "OpenFace manifest JSON")
	torrent := fs.String("torrent", "", "the model's .torrent file (default: the manifest's magnet link)")
	fs.Parse(args)
	byName := fs.NArg() == 1 && *manifest == "" && *torrent == ""
	if !byName && (fs.NArg() != 0 || *manifest == "") {
		return fmt.Errorf("usage: llmnet request <name | model-id>, or request --openface-manifest m.json [--torrent m.torrent]")
	}
	req := &pb.RequestInstallRequest{}
	var err error
	if byName {
		c, err := catalog.Open()
		if err != nil {
			return err
		}
		var warnings []string
		req.Manifest, req.Torrent, warnings, err = c.Prepare(ctx, fs.Arg(0))
		for _, w := range warnings {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
		if err != nil {
			return err
		}
	} else {
		if req.Manifest, err = os.ReadFile(*manifest); err != nil {
			return err
		}
		if *torrent != "" {
			if req.Torrent, err = os.ReadFile(*torrent); err != nil {
				return err
			}
		} else {
			warnMagnetOnly(ctx, req.Manifest)
		}
	}
	return withDaemon(func(c pb.DaemonClient) error {
		j, err := c.RequestInstall(ctx, req)
		if err != nil {
			return err
		}
		if j.State == pb.Job_STATE_PENDING_APPROVAL {
			fmt.Fprintf(os.Stderr, "waiting for approval, code %s: run `%s`\n", j.Code, daemonapi.ApproveCommand(j.Id))
		}
		return printProto(j)
	})
}

func cmdJobs(ctx context.Context) error {
	return withDaemon(func(c pb.DaemonClient) error {
		r, err := c.ListJobs(ctx, &pb.ListJobsRequest{})
		if err != nil {
			return err
		}
		return printProto(r)
	})
}

func cmdStatus(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	wait := fs.Bool("wait", false, "follow the job until it finishes")
	fs.Parse(args)
	if fs.NArg() == 0 && !*wait {
		return printStatus(ctx)
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: llmnet status, or llmnet status [--wait] <job-id>")
	}
	req := &pb.GetJobRequest{JobId: fs.Arg(0)}
	return withDaemon(func(c pb.DaemonClient) error {
		if !*wait {
			j, err := c.GetJob(ctx, req)
			if err != nil {
				return err
			}
			return printProto(j)
		}
		stream, err := c.InstallStatus(ctx, req)
		if err != nil {
			return err
		}
		var last *pb.Job
		for {
			j, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			last = j
			if j.State == pb.Job_STATE_DOWNLOADING && j.TotalBytes == 0 {
				fmt.Fprintf(os.Stderr, "\r\x1b[K%s: waiting for a peer to send the file list", j.State)
			} else {
				fmt.Fprintf(os.Stderr, "\r\x1b[K%-22s %d / %d bytes", j.State, j.DoneBytes, j.TotalBytes)
			}
		}
		fmt.Fprintln(os.Stderr)
		if err := printProto(last); err != nil {
			return err
		}
		if last.State != pb.Job_STATE_INSTALLED && last.State != pb.Job_STATE_REMOVED {
			os.Exit(3)
		}
		return nil
	})
}

// cmdRemove asks the daemon to remove a model. Like an install, it happens
// only once a person approves.
func cmdRemove(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: llmnet remove <model-id>")
	}
	return withDaemon(func(c pb.DaemonClient) error {
		j, err := c.RequestRemove(ctx, &pb.RequestRemoveRequest{ModelId: args[0]})
		if err != nil {
			return err
		}
		if j.State == pb.Job_STATE_PENDING_APPROVAL {
			fmt.Fprintf(os.Stderr, "waiting for approval, code %s: run `%s`\n", j.Code, daemonapi.ApproveCommand(j.Id))
		}
		return printProto(j)
	})
}

// printStatus says which security mode this is and whether the daemon answers.
func printStatus(ctx context.Context) error {
	socket, err := daemonapi.DefaultSocket()
	if err != nil {
		return err
	}
	out := struct {
		daemonapi.Mode
		Daemon  string `json:"daemon"` // running or not_running
		Socket  string `json:"socket"`
		Waiting int    `json:"waiting_for_approval"`
	}{Mode: daemonapi.CurrentMode(), Daemon: "not_running", Socket: socket}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, closeClient, err := daemonapi.Dial(socket, daemonapi.ClientCLI)
	if err != nil {
		return err
	}
	defer closeClient()
	switch r, err := c.ListJobs(ctx, &pb.ListJobsRequest{}); status.Code(err) {
	case codes.OK:
		out.Daemon = "running"
		for _, j := range r.Jobs {
			if j.State == pb.Job_STATE_PENDING_APPROVAL {
				out.Waiting++
			}
		}
	case codes.Unavailable:
	default:
		return fmt.Errorf("daemon: %s", status.Convert(err).Message())
	}
	return printJSON(out)
}

// warnMagnetOnly says what a request with no .torrent depends on. The daemon
// verifies the manifest; this only reads its magnet link.
func warnMagnetOnly(ctx context.Context, manifest []byte) {
	m, err := openface.Parse(manifest)
	if err != nil {
		return // the daemon will say what is wrong
	}
	fmt.Fprintln(os.Stderr, "note: without --torrent, nothing downloads until a BitTorrent peer sends the file list")
	warnBlocked(netcheck.CheckAll(ctx, netcheck.MagnetWebSeedHosts(m.MagnetURI), netcheck.Options{}), "web seed")
}

// cmdApprove shows a waiting request and asks the person: at the terminal, or
// in higher-security mode without root, in the macOS dialog. There is
// deliberately no --yes.
func cmdApprove(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: llmnet approve <job-id>")
	}
	socket, err := daemonapi.DefaultSocket()
	if err != nil {
		return err
	}
	dialog := store.SystemInstalled() && os.Geteuid() != 0
	if dialog {
		// Never hand an authorization reference to a socket named by
		// $LLMNET_SOCKET.
		socket = daemonapi.SystemSocket()
	}
	return withDaemonAt(socket, func(c pb.DaemonClient) error {
		j, err := c.GetJob(ctx, &pb.GetJobRequest{JobId: args[0]})
		if err != nil {
			return err
		}
		if j.State != pb.Job_STATE_PENDING_APPROVAL {
			return fmt.Errorf("job %s is not waiting for approval (%s)", j.Id, j.State)
		}
		action := "install:"
		if j.Kind == daemon.KindRemove {
			action = "REMOVE: "
		}
		fmt.Fprintf(os.Stderr, "Request %s\n  %s  %s\n  tier:     %s\n  signer:   %s\n", j.Code, action, j.Name, j.Tier, j.Signer)
		if j.LocalFiles {
			fmt.Fprintln(os.Stderr, "  files:    ones already on this computer, checked against the signature")
		}
		if j.Upstream != "" {
			fmt.Fprintf(os.Stderr, "  upstream: %s\n", j.Upstream)
		}
		if j.License != "" {
			fmt.Fprintf(os.Stderr, "  license:  %s\n", j.License)
		}
		fmt.Fprintf(os.Stderr, "  size:     %.1f MB in %d files\n  model ID: %s\n  expires:  in %s\n",
			float64(j.SizeBytes)/1e6, j.FileCount, j.ModelId, time.Until(j.Expires.AsTime()).Round(time.Second))
		if strings.HasPrefix(j.License, "llama") || j.License == "gemma" {
			fmt.Fprintln(os.Stderr, "  note:     this license has conditions on use and sharing; read it before approving")
		}
		if j.Tier == "mirror_attested" && j.Kind != daemon.KindRemove {
			fmt.Fprintln(os.Stderr, "  note:     a witness checked these files match the upstream commit; the publisher did not sign them")
		}
		fmt.Fprintf(os.Stderr, "  %s\n", daemonapi.CurrentMode().Sentence())
		req := &pb.ApproveRequest{JobId: j.Id, ModelId: j.ModelId}
		if dialog {
			form, free, err := authz.New()
			if errors.Is(err, authz.ErrUnsupported) {
				return fmt.Errorf("approving needs root: run `%s`", daemonapi.SudoApproveCommand(j.Id))
			} else if err != nil {
				return err
			}
			defer free()
			req.Authorization = form
			fmt.Fprintf(os.Stderr, "Approve in the macOS dialog, after checking that it shows code %s.\n", j.Code)
		} else if !confirm("Approve? [y/N] ") {
			fmt.Fprintf(os.Stderr, "not approved; to refuse it, run `%s deny %s`\n", daemonapi.Command(), j.Id)
			os.Exit(3)
		}
		id := j.Id
		j, err = c.Approve(ctx, req)
		if err != nil {
			if code := status.Code(err); dialog && (code == codes.PermissionDenied || code == codes.FailedPrecondition) {
				return fmt.Errorf("%s\nWithout a desktop (over SSH, say), run `%s`", status.Convert(err).Message(), daemonapi.SudoApproveCommand(id))
			}
			return err
		}
		fmt.Fprintf(os.Stderr, "approved; follow it with `%s status --wait %s`\n", daemonapi.Command(), j.Id)
		return nil
	})
}

func cmdDeny(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: llmnet deny <job-id>")
	}
	return withDaemon(func(c pb.DaemonClient) error {
		j, err := c.Deny(ctx, &pb.DenyRequest{JobId: args[0]})
		if err != nil {
			return err
		}
		return printProto(j)
	})
}

func cmdCancel(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: llmnet cancel <job-id>")
	}
	return withDaemon(func(c pb.DaemonClient) error {
		j, err := c.Cancel(ctx, &pb.CancelRequest{JobId: args[0]})
		if err != nil {
			return err
		}
		return printProto(j)
	})
}
