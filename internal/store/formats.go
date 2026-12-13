package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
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

const maxSafetensorsHeader = 100 << 20

// CheckHeader does a structural check of weight files. It is not a full
// parser; Phase 1 moves full parsing into a sandboxed process.
func CheckHeader(p string) error {
	switch strings.ToLower(path.Ext(p)) {
	case ".safetensors":
		return checkSafetensors(p)
	case ".gguf":
		return checkGGUF(p)
	}
	return nil
}

func checkSafetensors(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	var n uint64
	if err := binary.Read(f, binary.LittleEndian, &n); err != nil {
		return errors.New("safetensors: file too short")
	}
	if n == 0 || n > maxSafetensorsHeader || int64(8+n) > st.Size() {
		return fmt.Errorf("safetensors: bad header length %d", n)
	}
	hdr := make([]byte, n)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return err
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(hdr, &entries); err != nil {
		return fmt.Errorf("safetensors: header is not a JSON object: %w", err)
	}
	dataLen := st.Size() - int64(8+n)
	for name, raw := range entries {
		if name == "__metadata__" {
			continue
		}
		var t struct {
			Dtype   string  `json:"dtype"`
			Shape   []int64 `json:"shape"`
			Offsets []int64 `json:"data_offsets"`
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return fmt.Errorf("safetensors: tensor %q: %w", name, err)
		}
		if t.Dtype == "" || len(t.Offsets) != 2 || t.Offsets[0] < 0 || t.Offsets[0] > t.Offsets[1] || t.Offsets[1] > dataLen {
			return fmt.Errorf("safetensors: tensor %q has bad dtype or offsets", name)
		}
	}
	return nil
}

func checkGGUF(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	var hdr struct {
		Magic   [4]byte
		Version uint32
		Tensors uint64
		KVs     uint64
	}
	if err := binary.Read(f, binary.LittleEndian, &hdr); err != nil {
		return errors.New("gguf: file too short")
	}
	if string(hdr.Magic[:]) != "GGUF" {
		return errors.New("gguf: bad magic")
	}
	if hdr.Version < 2 || hdr.Version > 3 {
		return fmt.Errorf("gguf: unsupported version %d", hdr.Version)
	}
	if hdr.Tensors > 1<<20 || hdr.KVs > 1<<20 {
		return errors.New("gguf: implausible tensor or metadata count")
	}
	return nil
}
