package store

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// Weights must be safetensors or GGUF. Everything else must be a known
// data or documentation file. Anything that can execute code on load
// (pickle, Python) is refused, as is anything unrecognised.
var allowedExt = map[string]bool{
	".safetensors": true, ".gguf": true,
	".json": true, ".txt": true, ".md": true, ".jinja": true,
	".model": true, ".tiktoken": true, // sentencepiece / tiktoken tokenizers (data, not code)
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true,
}

var allowedNames = map[string]bool{
	"license": true, "notice": true, "readme": true, "copying": true, "use_policy": true,
}

var refusedExt = map[string]string{
	".bin": "pickle", ".pt": "pickle", ".pth": "pickle", ".pkl": "pickle", ".pickle": "pickle",
	".ckpt": "pickle", ".joblib": "pickle", ".npy": "pickle", ".npz": "pickle",
	".py": "Python code", ".pyc": "Python code", ".so": "native code", ".dll": "native code",
	".dylib": "native code", ".exe": "executable", ".sh": "script",
}

// CheckFormats refuses a model if any file is not on the allowlist.
func CheckFormats(files []modelid.File) error {
	var bad []string
	for _, f := range files {
		base := path.Base(f.Path)
		ext := strings.ToLower(path.Ext(base))
		stem := strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
		switch {
		case refusedExt[ext] != "":
			bad = append(bad, fmt.Sprintf("%s (%s)", f.Path, refusedExt[ext]))
		case allowedExt[ext], allowedNames[stem], allowedNames[strings.ToLower(base)]:
		default:
			bad = append(bad, f.Path+" (unrecognised file type)")
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("refusing to install: %s", strings.Join(bad, ", "))
	}
	return nil
}
