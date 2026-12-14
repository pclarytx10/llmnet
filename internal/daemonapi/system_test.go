package daemonapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/pclarytx10/llmnet/internal/authz"
	"github.com/pclarytx10/llmnet/internal/daemon"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/store"
)

func TestSystemModeNeedsRootToApprove(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("run as an ordinary user")
	}
	c, ctx, manifest := serveSystemForTest(t, func(context.Context, daemon.Source, string, func(int64, int64)) (string, error) {
		t.Error("downloaded without root's approval")
		return "", context.Canceled
	})
	j, err := c.RequestInstall(ctx, &pb.RequestInstallRequest{Manifest: manifest})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Approve(ctx, &pb.ApproveRequest{JobId: j.Id, ModelId: j.ModelId})
	if status.Code(err) != codes.PermissionDenied || !strings.Contains(err.Error(), "approve "+j.Id) {
		t.Fatalf("approve: %v", err)
	}
	// Whoever asked may withdraw it.
	if got, err := c.Cancel(ctx, &pb.CancelRequest{JobId: j.Id}); err != nil || got.State != pb.Job_STATE_CANCELLED {
		t.Fatal(got, err)
	}
}

func TestSystemModeApprovesInTheDialog(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("run as an ordinary user")
	}
	var prompts []string
	answer := authz.ErrRefused
	real := askPerson
	askPerson = func(form []byte, prompt string) error {
		if string(form) != "the form" {
			t.Errorf("form %q", form)
		}
		prompts = append(prompts, prompt)
		return answer
	}
	t.Cleanup(func() { askPerson = real })
	c, ctx, manifest := serveSystemForTest(t, func(context.Context, daemon.Source, string, func(int64, int64)) (string, error) {
		return "", context.Canceled
	})
	j, err := c.RequestInstall(ctx, &pb.RequestInstallRequest{Manifest: manifest})
	if err != nil {
		t.Fatal(err)
	}
	approve := &pb.ApproveRequest{JobId: j.Id, ModelId: j.ModelId, Authorization: []byte("the form")}
	if _, err := c.Approve(ctx, approve); status.Code(err) != codes.PermissionDenied {
		t.Fatal("refused in the dialog:", err)
	}
	if got, err := c.GetJob(ctx, &pb.GetJobRequest{JobId: j.Id}); err != nil || got.State != pb.Job_STATE_PENDING_APPROVAL {
		t.Fatal(got, err)
	}
	answer = nil
	got, err := c.Approve(ctx, approve)
	if err != nil || got.State == pb.Job_STATE_PENDING_APPROVAL {
		t.Fatal(got, err)
	}
	if len(prompts) != 2 || !strings.Contains(prompts[0], j.Name) || !strings.Contains(prompts[0], j.Code) ||
		!strings.Contains(prompts[0], "not signed by its publisher") {
		t.Fatal(prompts)
	}
}

// serveSystemForTest runs a higher-security daemon as the user running the
// test, and returns a client for it.
func serveSystemForTest(t *testing.T, fetch daemon.Fetcher) (pb.DaemonClient, context.Context, []byte) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "llmnet")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s, err := store.Open(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "run", "d.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	serveCtx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- ServeSystem(serveCtx, socket, daemon.Options{StateDir: filepath.Join(dir, "state"), Store: s,
			Fetch: fetch, Confirm: func(context.Context, string, string, []modelid.File) error { return nil }})
	}()
	t.Cleanup(func() {
		stop()
		if err := <-served; err != nil {
			t.Error(err)
		}
		cancel()
	})
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if st, err := os.Stat(socket); err == nil && st.Mode().Perm() == 0o666 {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("no socket open to all users")
		}
	}
	c, closeClient, err := Dial(socket, ClientCLI)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeClient() })
	return c, ctx, manifest
}
