package store

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The parsers here read files from strangers. They bound every count and
// length before using it, and are fuzzed. llmnet runs them in a separate,
// sandboxed process (internal/sandbox).

const (
	maxSafetensorsHeader = 100 << 20
	maxJSON              = 100 << 20
	maxGGUFCount         = 1 << 20
	maxGGUFString        = 64 << 20
	maxTemplate          = 1 << 20
)

// Checked reports whether CheckHeader reads files with this name.
func Checked(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".safetensors", ".gguf", ".json", ".jinja":
		return true
	}
	return false
}

// Kind is what CheckFile needs to know of a file's name: one of a few names
// that have their own rules, or else the extension.
func Kind(name string) string {
	switch base := strings.ToLower(filepath.Base(name)); base {
	case "config.json", "tokenizer.json", "tokenizer_config.json", "chat_template.json":
		return base
	default:
		return filepath.Ext(base)
	}
}

// CheckHeader does a structural check of a weight or JSON file.
func CheckHeader(p string) error {
	if !Checked(p) {
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return CheckFile(Kind(p), f)
}

// CheckFile is CheckHeader for an open file of the given Kind.
func CheckFile(kind string, f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	switch kind = strings.ToLower(kind); kind {
	case ".safetensors":
		return checkSafetensors(f, st.Size())
	case ".gguf":
		return checkGGUF(f, st.Size())
	case ".json", "config.json", "tokenizer.json", "tokenizer_config.json", "chat_template.json":
		return checkJSON(kind, f, st.Size())
	case ".jinja":
		if st.Size() > maxTemplate {
			return errors.New("chat template: file is implausibly large")
		}
		b, err := io.ReadAll(io.LimitReader(f, maxTemplate))
		if err != nil {
			return err
		}
		return checkTemplate(string(b))
	}
	return nil
}

func checkJSON(kind string, r io.Reader, size int64) error {
	if size > maxJSON {
		return errors.New("json: file is implausibly large")
	}
	b, err := io.ReadAll(io.LimitReader(r, maxJSON))
	if err != nil {
		return err
	}
	if !json.Valid(b) {
		return errors.New("json: not valid JSON")
	}
	switch kind {
	case "config.json":
		return checkConfig(b)
	case "tokenizer.json":
		return checkTokenizer(b)
	case "tokenizer_config.json", "chat_template.json":
		return checkTemplateField(b)
	}
	return nil
}

// dtypeBits are the element sizes of the safetensors types. A type not here
// has its offsets checked but not its size.
var dtypeBits = map[string]uint64{
	"BOOL": 8, "U8": 8, "I8": 8, "F8_E4M3": 8, "F8_E5M2": 8,
	"U16": 16, "I16": 16, "F16": 16, "BF16": 16,
	"U32": 32, "I32": 32, "F32": 32,
	"U64": 64, "I64": 64, "F64": 64, "C64": 64,
}

func checkSafetensors(r io.Reader, size int64) error {
	var n uint64
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return errors.New("safetensors: file too short")
	}
	if n == 0 || n > maxSafetensorsHeader || n > uint64(size-8) {
		return fmt.Errorf("safetensors: bad header length %d", n)
	}
	hdr := make([]byte, n)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return err
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(hdr, &entries); err != nil {
		return fmt.Errorf("safetensors: header is not a JSON object: %w", err)
	}
	dataLen := uint64(size) - 8 - n
	var spans [][2]uint64
	for name, raw := range entries {
		if name == "__metadata__" {
			continue
		}
		var t struct {
			Dtype   string   `json:"dtype"`
			Shape   []uint64 `json:"shape"`
			Offsets []uint64 `json:"data_offsets"`
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return fmt.Errorf("safetensors: tensor %.100q: %w", name, err)
		}
		if t.Dtype == "" || len(t.Offsets) != 2 || t.Offsets[0] > t.Offsets[1] || t.Offsets[1] > dataLen {
			return fmt.Errorf("safetensors: tensor %.100q has bad dtype or offsets", name)
		}
		if width := dtypeBits[t.Dtype]; width != 0 {
			total := width
			for _, d := range t.Shape {
				hi, lo := bits.Mul64(total, d)
				if hi != 0 {
					return fmt.Errorf("safetensors: tensor %.100q has an impossible shape", name)
				}
				total = lo
			}
			if total%8 != 0 || total/8 != t.Offsets[1]-t.Offsets[0] {
				return fmt.Errorf("safetensors: tensor %.100q: size does not match its shape", name)
			}
		}
		spans = append(spans, [2]uint64{t.Offsets[0], t.Offsets[1]})
	}
	// The format requires the tensors to cover the data exactly: no overlap,
	// and no unlisted bytes.
	slices.SortFunc(spans, func(a, b [2]uint64) int {
		if a[0] != b[0] {
			if a[0] < b[0] {
				return -1
			}
			return 1
		}
		if a[1] < b[1] {
			return -1
		}
		if a[1] > b[1] {
			return 1
		}
		return 0
	})
	var end uint64
	for _, s := range spans {
		if s[0] != end {
			return errors.New("safetensors: tensors overlap or leave gaps")
		}
		end = s[1]
	}
	if end != dataLen {
		return errors.New("safetensors: data after the last tensor")
	}
	return nil
}

// ggmlTypes are the tensor types: how many elements make a block, and the
// bytes in one. A type not here has only its offset checked.
var ggmlTypes = map[uint32]struct{ elements, bytes uint64 }{
	0: {1, 4}, 1: {1, 2}, // F32, F16
	2: {32, 18}, 3: {32, 20}, // Q4_0, Q4_1
	6: {32, 22}, 7: {32, 24}, 8: {32, 34}, 9: {32, 36}, // Q5_0, Q5_1, Q8_0, Q8_1
	10: {256, 84}, 11: {256, 110}, 12: {256, 144}, 13: {256, 176}, 14: {256, 210}, 15: {256, 292}, // Q2_K to Q8_K
	16: {256, 66}, 17: {256, 74}, 18: {256, 98}, 19: {256, 50}, 20: {32, 18}, 21: {256, 110}, // IQ2 to IQ4_NL
	22: {256, 82}, 23: {256, 138}, 29: {256, 58},
	24: {1, 1}, 25: {1, 2}, 26: {1, 4}, 27: {1, 8}, 28: {1, 8}, 30: {1, 2}, // I8 to BF16
}

// tensorBytes is the size a tensor's dimensions and type give, 0 for a type
// not known.
func tensorBytes(dims []uint64, typ uint32) (uint64, error) {
	t, ok := ggmlTypes[typ]
	if !ok {
		return 0, nil
	}
	row, rows := uint64(1), uint64(1)
	for i, d := range dims {
		if i == 0 {
			row = d
			continue
		}
		hi, lo := bits.Mul64(rows, d)
		if hi != 0 {
			return 0, errors.New("gguf: a tensor has an impossible shape")
		}
		rows = lo
	}
	if row%t.elements != 0 {
		return 0, errors.New("gguf: a tensor's row is not a whole number of blocks")
	}
	hi, blocks := bits.Mul64(row/t.elements, rows)
	hi2, n := bits.Mul64(blocks, t.bytes)
	if hi != 0 || hi2 != 0 {
		return 0, errors.New("gguf: a tensor has an impossible shape")
	}
	return n, nil
}

// gguf reads a GGUF header, keeping count of the position.
type gguf struct {
	r   *bufio.Reader
	pos uint64
	err error
}

func (g *gguf) bytes(n uint64) []byte {
	if g.err != nil {
		return make([]byte, n)
	}
	b := make([]byte, n)
	_, g.err = io.ReadFull(g.r, b)
	g.pos += n
	return b
}

func (g *gguf) skip(n uint64) {
	if g.err != nil {
		return
	}
	var done int
	done, g.err = g.r.Discard(int(n))
	g.pos += uint64(done)
}

func (g *gguf) u32() uint32 { return binary.LittleEndian.Uint32(g.bytes(4)) }
func (g *gguf) u64() uint64 { return binary.LittleEndian.Uint64(g.bytes(8)) }

// str skips a string of at most max bytes, or returns it if keep.
func (g *gguf) str(max uint64, keep bool) string {
	n := g.u64()
	if g.err == nil && n > max {
		g.err = errors.New("string too long")
	}
	if g.err != nil {
		return ""
	}
	if keep {
		return string(g.bytes(n))
	}
	g.skip(n)
	return ""
}

// widths of the fixed-size value types; 8 is a string and 9 an array.
var ggufWidth = map[uint32]uint64{0: 1, 1: 1, 2: 2, 3: 2, 4: 4, 5: 4, 6: 4, 7: 1, 10: 8, 11: 8, 12: 8}

// value skips one value and returns it when it is an unsigned integer.
func (g *gguf) value(typ uint32, depth int) (n uint64) {
	switch {
	case ggufWidth[typ] != 0:
		b := g.bytes(ggufWidth[typ])
		if typ == 4 {
			n = uint64(binary.LittleEndian.Uint32(b))
		} else if typ == 10 {
			n = binary.LittleEndian.Uint64(b)
		}
	case typ == 8:
		g.str(maxGGUFString, false)
	case typ == 9 && depth < 4:
		elem, count := g.u32(), g.u64()
		if w := ggufWidth[elem]; w != 0 {
			if count > maxGGUFString {
				g.err = errors.New("array too long")
			}
			g.skip(count * w)
			return 0
		}
		if count > maxGGUFCount*16 {
			g.err = errors.New("array too long")
		}
		for i := uint64(0); i < count && g.err == nil; i++ {
			g.value(elem, depth+1)
		}
	default:
		if g.err == nil {
			g.err = fmt.Errorf("bad value type %d", typ)
		}
	}
	return n
}

func checkGGUF(r io.Reader, size int64) error {
	g := &gguf{r: bufio.NewReader(r)}
	magic := g.bytes(4)
	version, tensors, kvs := g.u32(), g.u64(), g.u64()
	switch {
	case g.err != nil:
		return errors.New("gguf: file too short")
	case string(magic) != "GGUF":
		return errors.New("gguf: bad magic")
	case version < 2 || version > 3:
		return fmt.Errorf("gguf: unsupported version %d", version)
	case tensors > maxGGUFCount || kvs > maxGGUFCount:
		return errors.New("gguf: implausible tensor or metadata count")
	}
	alignment := uint64(32)
	for i := uint64(0); i < kvs && g.err == nil; i++ {
		key := g.str(65535, true)
		typ := g.u32()
		if typ == 8 && strings.HasPrefix(key, "tokenizer.chat_template") {
			if t := g.str(maxTemplate, true); g.err == nil {
				if err := checkTemplate(t); err != nil {
					return fmt.Errorf("gguf: %w", err)
				}
			}
			continue
		}
		if v := g.value(typ, 0); key == "general.alignment" {
			alignment = v
		}
	}
	if g.err == nil && (alignment == 0 || alignment > 1<<20 || alignment&(alignment-1) != 0) {
		return errors.New("gguf: bad alignment")
	}
	var spans [][2]uint64 // each tensor's offset and size
	for i := uint64(0); i < tensors && g.err == nil; i++ {
		g.str(65535, false)
		n := g.u32()
		if n > 4 {
			return errors.New("gguf: too many dimensions")
		}
		var dims []uint64
		for range n {
			dims = append(dims, g.u64())
		}
		typ := g.u32()
		offset := g.u64()
		if g.err != nil {
			break
		}
		if offset%alignment != 0 {
			return errors.New("gguf: misaligned tensor")
		}
		length, err := tensorBytes(dims, typ)
		if err != nil {
			return err
		}
		spans = append(spans, [2]uint64{offset, length})
	}
	if g.err != nil {
		return fmt.Errorf("gguf: truncated or malformed header: %w", g.err)
	}
	if tensors == 0 {
		return nil
	}
	start := (g.pos + alignment - 1) / alignment * alignment
	if start >= uint64(size) {
		return errors.New("gguf: a tensor starts past the end of the file")
	}
	data := uint64(size) - start
	slices.SortFunc(spans, func(a, b [2]uint64) int { return cmp.Compare(a[0], b[0]) })
	var end uint64
	for _, s := range spans {
		switch {
		case s[0] >= data:
			return errors.New("gguf: a tensor starts past the end of the file")
		case s[1] > data-s[0]:
			return errors.New("gguf: a tensor runs past the end of the file")
		case s[0] < end:
			return errors.New("gguf: tensors overlap")
		}
		end = s[0] + s[1]
	}
	return nil
}
