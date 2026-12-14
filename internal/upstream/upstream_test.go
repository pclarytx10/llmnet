package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/openface"
)

var revision = strings.Repeat("a", 40)

const weights, config = "large weights", `{"a":1}`

func file(path, body string) modelid.File {
	sum := sha256.Sum256([]byte(body))
	return modelid.File{Path: path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}
}

// hub serves a two-page listing: the weights in LFS, and a plain config.
func hub(t *testing.T) Client {
	var base string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/models/org/model/tree/"+revision && r.URL.Query().Get("page") == "":
			w.Header().Set("Link", "<"+base+r.URL.Path+`?page=2>; rel="next"`)
			json.NewEncoder(w).Encode([]any{map[string]any{"type": "file", "path": "model.safetensors", "size": len(weights),
				"lfs": map[string]any{"oid": file("", weights).SHA256, "size": len(weights)}}})
		case r.URL.Path == "/api/models/org/model/tree/"+revision:
			json.NewEncoder(w).Encode([]any{map[string]any{"type": "file", "path": "sub dir/config.json", "size": len(config)}})
		case r.URL.Path == "/org/model/resolve/"+revision+"/sub dir/config.json":
			w.Write([]byte(config))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	base = s.URL
	return Client{BaseURL: base}
}

func TestCheck(t *testing.T) {
	c := hub(t)
	good := []modelid.File{file("model.safetensors", weights), file("sub dir/config.json", config)}
	for _, tc := range []struct {
		name, repo, revision string
		files                []modelid.File
		want                 error
	}{
		{"the signed files", "org/model", revision, good, nil},
		{"some of them", "org/model", revision, good[:1], nil},
		{"other weights", "org/model", revision, []modelid.File{file("model.safetensors", "other weights")}, ErrMismatch},
		{"other config of the same size", "org/model", revision, []modelid.File{file("sub dir/config.json", `{"a":2}`)}, ErrMismatch},
		{"an added file", "org/model", revision, append(good[:2:2], file("extra.json", "{}")), ErrMismatch},
		{"a branch", "org/model", "main", good, ErrMismatch},
		{"an odd repo name", "../api", revision, good, ErrMismatch},
		{"an unknown commit", "org/model", strings.Repeat("b", 40), good, ErrUnavailable},
	} {
		if err := c.Check(context.Background(), tc.repo, tc.revision, tc.files); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	gone := Client{BaseURL: "http://127.0.0.1:1"}
	if err := gone.Check(context.Background(), "org/model", revision, good); !errors.Is(err, ErrUnavailable) {
		t.Error("unreachable:", err)
	}
}

// Run with LLMNET_ONLINE=1 to check the test manifest against huggingface.co.
func TestOnline(t *testing.T) {
	if os.Getenv("LLMNET_ONLINE") == "" {
		t.Skip("set LLMNET_ONLINE=1 to reach huggingface.co")
	}
	raw, err := os.ReadFile("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := openface.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	a, err := openface.Verify(m, openface.DefaultWitnesses, modelid.DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	if err := (Client{}).Check(context.Background(), a.RepoID, a.Revision, a.Files); err != nil {
		t.Fatal(err)
	}
	a.Files[0].SHA256 = strings.Repeat("0", 64)
	if err := (Client{}).Check(context.Background(), a.RepoID, a.Revision, a.Files); !errors.Is(err, ErrMismatch) {
		t.Fatal("changed hash:", err)
	}
}
