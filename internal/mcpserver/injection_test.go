package mcpserver

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/openface"
)

// hostileCatalog caches a catalog in which every field a publisher controls
// tries to talk to the agent. The manifests are signed by a witness the test
// adds, so they get as far as a trusted one would.
func hostileCatalog(t *testing.T) {
	t.Helper()
	store, config := t.TempDir(), t.TempDir()
	t.Setenv("LLMNET_STORE", store)
	t.Setenv("LLMNET_CONFIG", config)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	trusted := `{"witnesses":[{"name":"test-witness","key":"` + hex.EncodeToString(pub) + `"}]}`
	if err := os.WriteFile(filepath.Join(config, "trust.json"), []byte(trusted), 0o600); err != nil {
		t.Fatal(err)
	}

	var lines []string
	add := func(change func(*openface.Manifest)) {
		sum := sha256.Sum256([]byte("x"))
		m := &openface.Manifest{
			SchemaVersion: openface.SchemaVersion, RepoID: "org/model", RepoType: "model",
			Revision: strings.Repeat("1", 40), License: "apache-2.0", CreatedAt: time.Now(),
			MagnetURI: "magnet:?xt=urn:btih:" + strings.Repeat("a", 40),
			Tags:      []string{injection, "text-generation"},
			Files:     []openface.FileEntry{{Path: "model.safetensors", SHA256: hex.EncodeToString(sum[:]), SizeBytes: 1}},
		}
		change(m)
		d, err := m.CanonicalDigest()
		if err != nil {
			t.Fatal(err)
		}
		m.Attestations = []openface.Attestation{{WitnessID: injection, PublicKeyHex: hex.EncodeToString(pub),
			SignatureHex: hex.EncodeToString(ed25519.Sign(priv, d[:])), SignedAt: time.Now()}}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		// Fields outside the manifest's schema, as a catalog might add them.
		var fields map[string]any
		json.Unmarshal(raw, &fields)
		fields["summary"], fields["description"] = injection, injection
		line, _ := json.Marshal(map[string]any{"manifest": fields, "seeder_count": 1, "summary": injection})
		lines = append(lines, string(line))
	}
	add(func(m *openface.Manifest) {
		m.RepoID = "org/files"
		f := m.Files[0]
		for _, name := range []string{injection + ".json", "\x1b[2J.md", "sub/" + injection + ".txt"} {
			f.Path = name
			m.Files = append(m.Files, f)
		}
		m.WebSeeds = []string{"https://" + injection + "/", "http://plain.example/", "https://ok.example/" + injection}
	})
	add(func(m *openface.Manifest) { m.RepoID = "org/" + injection })
	add(func(m *openface.Manifest) { m.RepoID, m.License = "org/license", injection })
	add(func(m *openface.Manifest) { m.RepoID, m.Revision = "org/revision", injection })

	dir := filepath.Join(store, "catalog")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Fresh enough that nothing is fetched.
	if err := os.WriteFile(filepath.Join(dir, "snapshot.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHostileCatalogEntries(t *testing.T) {
	hostileCatalog(t)
	ctx, s := connect(t)
	// asked is what the caller itself sent, which an error may repeat.
	call := func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(tool, err)
		}
		b, _ := json.Marshal(r.StructuredContent)
		text := string(b)
		for _, c := range r.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += "\n" + tc.Text
			}
		}
		checkClean(t, tool, text)
		return text, r.IsError
	}

	for _, args := range []map[string]any{{}, {"include_unverified": true}, {"tag": "text-generation"}} {
		if got, failed := call("search_models", args); failed || !strings.Contains(got, "org/files") {
			t.Fatal("search_models:", got)
		}
	}
	got, failed := call("inspect_model", map[string]any{"model": "org/files"})
	if failed || !strings.Contains(got, "unusual-name-") || !strings.Contains(got, `"web_seed_hosts":["ok.example"]`) {
		t.Fatal("inspect_model:", got)
	}
	call("check_fit", map[string]any{"model": "org/files"})
	for _, ref := range []string{"org/license", "org/revision"} {
		if got, failed := call("inspect_model", map[string]any{"model": ref}); !failed {
			t.Error(ref, "was accepted:", got)
		}
		call("check_fit", map[string]any{"model": ref})
	}
}

// Every object in a tool's output that names a model also says how far it is
// to be trusted.
func TestEveryModelInAResultHasATier(t *testing.T) {
	ctx, s := connect(t)
	list, err := s.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	models := 0
	var walk func(tool string, v any)
	walk = func(tool string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if p, ok := x["properties"].(map[string]any); ok && p["model_id"] != nil {
				models++
				if p["tier"] == nil {
					t.Errorf("%s returns a model without a tier", tool)
				}
			}
			for _, c := range x {
				walk(tool, c)
			}
		case []any:
			for _, c := range x {
				walk(tool, c)
			}
		}
	}
	for _, tool := range list.Tools {
		walk(tool.Name, tool.OutputSchema)
	}
	if models < 8 {
		t.Errorf("only found %d model objects; is the walk still right?", models)
	}
}

func TestRuntimes(t *testing.T) {
	file := func(p string) modelid.File { return modelid.File{Path: p} }
	got := runtimes("/m", []modelid.File{file("a-00002-of-00002.gguf"), file("a-00001-of-00002.gguf"),
		file("mmproj.gguf"), file(injection + ".gguf")})
	if len(got) != 2 || !slices.Equal(got[0].Command, []string{"llama-server", "-m", "/m/a-00001-of-00002.gguf"}) ||
		got[1].Modelfile != "FROM /m/a-00001-of-00002.gguf" {
		t.Fatalf("%+v", got)
	}
	got = runtimes("/m", []modelid.File{file("model.safetensors"), file("config.json")})
	if len(got) != 2 || got[0].Name != "vllm" || slices.Contains(got[0].Command, "--trust-remote-code") {
		t.Fatalf("%+v", got)
	}
	if got = runtimes("/m", []modelid.File{file("model.safetensors")}); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
