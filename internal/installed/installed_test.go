package installed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pclarytx10/llmnet/internal/daemon"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/store"
)

// With a daemon, reads go to it and are logged; without one, they still work.
func TestThroughTheDaemon(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "llmnet") // socket paths are short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("XDG_RUNTIME_DIR", home)
	t.Setenv("LLMNET_STORE", "")
	// A machine set up for higher security would answer with its own store.
	was := store.SystemInstalled
	store.SystemInstalled = func() bool { return false }
	t.Cleanup(func() { store.SystemInstalled = was })
	socket, err := daemonapi.DefaultSocket()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := Source(daemonapi.ClientCLI)

	if list, err := c.List(ctx); err != nil || len(list) != 0 {
		t.Fatal("without a daemon:", list, err)
	}

	st, err := store.Open(filepath.Join(home, "daemon-store"))
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(home, "state")
	run, stop := context.WithCancel(ctx)
	done := make(chan error)
	go func() { done <- daemonapi.Serve(run, socket, daemon.Options{StateDir: state, Store: st}) }()
	t.Cleanup(func() { stop(); <-done })
	for i := 0; ; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if i > 100 {
			t.Fatal("the daemon didn't start")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if list, err := c.List(ctx); err != nil || len(list) != 0 {
		t.Fatal("through the daemon:", list, err)
	}
	if _, _, err := c.Path(ctx, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatal("found a model that isn't there")
	}
	log, err := os.ReadFile(filepath.Join(state, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"list_models", "get_model"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("not logged: %s in %s", want, log)
		}
	}
}
