package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/daemon"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/store"
)

const manifestPath = "../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json"

func TestInstallTools(t *testing.T) {
	// Short path: Unix socket names are limited to about 100 bytes.
	dir, err := os.MkdirTemp("/tmp", "llmnet")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "run", "d.sock")
	t.Setenv("LLMNET_SOCKET", socket)
	allow(t, dir, filepath.Dir(manifestPath))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := New().Connect(ctx, serverSide, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	call := func(tool string, args map[string]any) (JobOutput, string) {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if r.IsError {
			return JobOutput{}, r.Content[0].(*mcp.TextContent).Text
		}
		b, err := json.Marshal(r.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var out JobOutput
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out, ""
	}

	// An agent gets no way to answer an approval.
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	want := []string{"check_fit", "check_network", "get_model_path", "inspect_model", "install_model", "install_status", "list_installed", "model_id", "remove_model", "search_models", "verify_model", "verify_openface_model"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools = %v", names)
	}

	if _, problem := call("install_model", map[string]any{"manifest": manifestPath}); !strings.Contains(problem, "isn't running") {
		t.Fatalf("without a daemon: %q", problem)
	}

	s, err := store.Open(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	serveCtx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() {
		served <- daemonapi.Serve(serveCtx, socket, daemon.Options{
			StateDir: filepath.Join(dir, "state"), Store: s,
			Confirm: func(context.Context, string, string, []modelid.File) error { return nil },
			Fetch: func(context.Context, daemon.Source, string, func(int64, int64)) (string, error) {
				t.Error("downloaded without approval")
				return "", context.Canceled
			},
		})
	}()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("no socket")
		}
	}

	job, problem := call("install_model", map[string]any{"manifest": manifestPath})
	if problem != "" || job.State != "pending_approval" || job.Tier != "mirror_attested" || job.SizeBytes != 289599545 ||
		!strings.Contains(job.NextStep, "approve "+job.JobID) || !strings.Contains(job.NextStep, job.Code) {
		t.Fatalf("install_model = %+v, %q", job, problem)
	}
	if again, _ := call("install_status", map[string]any{"job_id": job.JobID}); again.State != "pending_approval" {
		t.Fatalf("install_status = %+v", again)
	}
	if _, problem := call("install_status", map[string]any{"job_id": "nope"}); problem == "" {
		t.Fatal("unknown job accepted")
	}
	if _, problem := call("install_model", map[string]any{"manifest": dir}); !strings.Contains(problem, "regular file") {
		t.Fatalf("directory as manifest: %q", problem)
	}

	c, closeClient, err := daemonapi.Dial(socket, daemonapi.ClientCLI)
	if err != nil {
		t.Fatal(err)
	}
	defer closeClient()
	if _, err := c.Deny(ctx, &pb.DenyRequest{JobId: job.JobID}); err != nil {
		t.Fatal(err)
	}
	if denied, _ := call("install_status", map[string]any{"job_id": job.JobID}); denied.State != "denied" {
		t.Fatalf("after deny: %+v", denied)
	}
}

func TestFence(t *testing.T) {
	got := fence("bad\x1b[2J\nfile " + strings.Repeat("x", 400))
	if strings.ContainsAny(got, "\x1b\n") || len(got) > 303 {
		t.Fatalf("fence = %q", got)
	}
}
