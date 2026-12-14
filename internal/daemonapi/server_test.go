package daemonapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/pclarytx10/llmnet/internal/daemon"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
)

func TestInstallOverSocket(t *testing.T) {
	// Short path: Unix socket names are limited to about 100 bytes.
	dir, err := os.MkdirTemp("/tmp", "llmnet")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
		os.RemoveAll(dir)
	})

	h := []byte(`{"w":{"dtype":"U8","shape":[4],"data_offsets":[0,4]}}`)
	model := append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(h))), h...), 1, 2, 3, 4)
	sum := sha256.Sum256(model)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	man := &openface.Manifest{
		SchemaVersion: openface.SchemaVersion, RepoID: "org/model", RepoType: "model",
		Revision: strings.Repeat("1", 40), CreatedAt: time.Now(),
		MagnetURI: "magnet:?xt=urn:btih:" + strings.Repeat("a", 40),
		Files:     []openface.FileEntry{{Path: "model.safetensors", SHA256: hex.EncodeToString(sum[:]), SizeBytes: int64(len(model))}},
	}
	d, err := man.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	man.Attestations = []openface.Attestation{{WitnessID: "w", PublicKeyHex: hex.EncodeToString(pub),
		SignatureHex: hex.EncodeToString(ed25519.Sign(priv, d[:])), SignedAt: time.Now()}}
	manifest, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}

	s, err := store.Open(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	opts := daemon.Options{
		StateDir: filepath.Join(dir, "state"), Store: s,
		Witnesses: []openface.Witness{{Name: "test-witness", PublicKey: pub}},
		Confirm:   func(context.Context, string, string, []modelid.File) error { return nil },
		Fetch: func(_ context.Context, _ daemon.Source, q string, _ func(int64, int64)) (string, error) {
			if err := os.MkdirAll(q, 0o700); err != nil {
				return "", err
			}
			return q, os.WriteFile(filepath.Join(q, "model.safetensors"), model, 0o600)
		},
	}
	socket := filepath.Join(dir, "run", "d.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	served := make(chan error, 1)
	serveCtx, stop := context.WithCancel(ctx)
	go func() { served <- Serve(serveCtx, socket, opts) }()
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("no socket")
		}
	}
	for path, want := range map[string]os.FileMode{socket: 0o600, filepath.Dir(socket): 0o700} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, st.Mode(), err)
		}
	}
	if err := Serve(ctx, socket, opts); err == nil {
		t.Fatal("a second daemon started on the same state")
	}
	other := opts
	other.StateDir = filepath.Join(dir, "other-state")
	if err := Serve(ctx, socket, other); err == nil {
		t.Fatal("a second daemon took over the socket")
	}

	c, closeClient, err := Dial(socket, ClientCLI)
	if err != nil {
		t.Fatal(err)
	}
	defer closeClient()
	j, err := c.RequestInstall(ctx, &pb.RequestInstallRequest{Manifest: manifest})
	if err != nil {
		t.Fatal(err)
	}
	if j.State != pb.Job_STATE_PENDING_APPROVAL {
		t.Fatalf("state %s", j.State)
	}
	_, err = c.Approve(ctx, &pb.ApproveRequest{JobId: j.Id, ModelId: strings.Repeat("0", 64)})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("wrong model: %v", err)
	}
	if _, err := c.Deny(ctx, &pb.DenyRequest{JobId: "nope"}); status.Code(err) != codes.NotFound {
		t.Fatalf("unknown job: %v", err)
	}
	stream, err := c.InstallStatus(ctx, &pb.GetJobRequest{JobId: j.Id})
	if err != nil {
		t.Fatal(err)
	}
	if first, err := stream.Recv(); err != nil || first.State != pb.Job_STATE_PENDING_APPROVAL {
		t.Fatalf("first status: %v, %v", first, err)
	}
	if _, err := c.Approve(ctx, &pb.ApproveRequest{JobId: j.Id, ModelId: j.ModelId}); err != nil {
		t.Fatal(err)
	}
	var last *pb.Job
	for {
		next, err := stream.Recv()
		if err != nil {
			break
		}
		last = next
	}
	if last == nil || last.State != pb.Job_STATE_INSTALLED {
		t.Fatalf("last status: %v", last)
	}

	stop()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(opts.StateDir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	// The socket's peer credentials reach the log.
	if !strings.Contains(string(log), `"process":"daemonapi`) {
		t.Errorf("audit log has no process name: %s", log)
	}
}
