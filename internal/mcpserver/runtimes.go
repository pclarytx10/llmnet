package mcpserver

import (
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// Runtime is one way to load an installed model. The command is a list of
// arguments, so nothing in it is read by a shell. llmnet never runs it, and
// none of them turns on a runtime's option to execute code from a model.
type Runtime struct {
	Name      string   `json:"name"` // llama.cpp, vllm or ollama
	Command   []string `json:"command,omitempty"`
	Modelfile string   `json:"modelfile,omitempty" jsonschema:"for ollama: save as Modelfile, then ollama create <name> -f Modelfile"`
}

var laterShard = regexp.MustCompile(`-(\d{5})-of-\d{5}\.gguf$`)

// runtimes suggests how to load the files installed in dir.
func runtimes(dir string, files []modelid.File) []Runtime {
	var ggufs []string
	safetensors, config := false, false
	for _, f := range files {
		lower := strings.ToLower(f.Path)
		switch path.Ext(lower) {
		case ".gguf":
			// A sharded model is loaded from its first part.
			m := laterShard.FindStringSubmatch(lower)
			if modelid.PlainPath(f.Path) && (m == nil || m[1] == "00001") && !strings.HasPrefix(path.Base(lower), "mmproj") {
				ggufs = append(ggufs, f.Path)
			}
		case ".safetensors":
			safetensors = true
		}
		config = config || f.Path == "config.json"
	}
	slices.Sort(ggufs)
	out := []Runtime{}
	// Several GGUF files are usually alternatives; each gets its own line.
	for _, g := range ggufs {
		p := filepath.Join(dir, filepath.FromSlash(g))
		out = append(out, Runtime{Name: "llama.cpp", Command: []string{"llama-server", "-m", p}},
			Runtime{Name: "ollama", Modelfile: "FROM " + p})
	}
	if safetensors && config {
		out = append(out, Runtime{Name: "vllm", Command: []string{"vllm", "serve", dir}},
			Runtime{Name: "ollama", Modelfile: "FROM " + dir})
	}
	return out
}
