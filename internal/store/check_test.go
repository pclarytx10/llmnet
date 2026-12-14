package store

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func ggufString(b []byte, s string) []byte {
	return append(binary.LittleEndian.AppendUint64(b, uint64(len(s))), s...)
}

// goodGGUF has two metadata values and one 8-byte tensor.
func goodGGUF() []byte {
	g := []byte("GGUF")
	g = binary.LittleEndian.AppendUint32(g, 3)
	g = binary.LittleEndian.AppendUint64(g, 1) // tensors
	g = binary.LittleEndian.AppendUint64(g, 2) // metadata
	g = ggufString(g, "general.alignment")
	g = binary.LittleEndian.AppendUint32(g, 4) // uint32
	g = binary.LittleEndian.AppendUint32(g, 32)
	g = ggufString(g, "tokenizer.ggml.tokens")
	g = binary.LittleEndian.AppendUint32(g, 9) // array
	g = binary.LittleEndian.AppendUint32(g, 8) // of strings
	g = binary.LittleEndian.AppendUint64(g, 2)
	g = ggufString(ggufString(g, "a"), "b")
	g = ggufString(g, "w")
	g = binary.LittleEndian.AppendUint32(g, 1)
	g = binary.LittleEndian.AppendUint64(g, 2)
	g = binary.LittleEndian.AppendUint32(g, 0) // F32
	g = binary.LittleEndian.AppendUint64(g, 0) // offset
	for len(g)%32 != 0 {
		g = append(g, 0)
	}
	return append(g, make([]byte, 8)...)
}

func st(header string, data int) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	return append(append(b, header...), make([]byte, data)...)
}

func TestParsers(t *testing.T) {
	g := goodGGUF()
	if err := checkGGUF(bytes.NewReader(g), int64(len(g))); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < len(g)-8; n++ {
		if checkGGUF(bytes.NewReader(g[:n]), int64(n)) == nil {
			t.Fatalf("truncated to %d bytes accepted", n)
		}
	}
	good := st(`{"__metadata__":{},"a":{"dtype":"F32","shape":[2],"data_offsets":[0,8]},"b":{"dtype":"U8","shape":[],"data_offsets":[8,9]},"z":{"dtype":"NEW","shape":[0],"data_offsets":[9,9]}}`, 9)
	if err := checkSafetensors(bytes.NewReader(good), int64(len(good))); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"overlap":  st(`{"a":{"dtype":"U8","shape":[4],"data_offsets":[0,4]},"b":{"dtype":"U8","shape":[4],"data_offsets":[2,6]}}`, 6),
		"gap":      st(`{"a":{"dtype":"U8","shape":[2],"data_offsets":[2,4]}}`, 4),
		"trailing": st(`{"a":{"dtype":"U8","shape":[2],"data_offsets":[0,2]}}`, 4),
		"shape":    st(`{"a":{"dtype":"F32","shape":[2],"data_offsets":[0,4]}}`, 4),
		"overflow": st(`{"a":{"dtype":"F64","shape":[9223372036854775807,9],"data_offsets":[0,4]}}`, 4),
		"negative": st(`{"a":{"dtype":"U8","shape":[-1],"data_offsets":[0,4]}}`, 4),
	} {
		if checkSafetensors(bytes.NewReader(b), int64(len(b))) == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func FuzzSafetensors(f *testing.F) {
	f.Add(st(`{"a":{"dtype":"F32","shape":[2],"data_offsets":[0,8]}}`, 8))
	f.Fuzz(func(t *testing.T, b []byte) { checkSafetensors(bytes.NewReader(b), int64(len(b))) })
}

func FuzzGGUF(f *testing.F) {
	f.Add(goodGGUF())
	f.Fuzz(func(t *testing.T, b []byte) { checkGGUF(bytes.NewReader(b), int64(len(b))) })
}

// tensorGGUF has one tensor of the given type and row length, and data bytes.
func tensorGGUF(typ uint32, row uint64, data int) []byte {
	g := []byte("GGUF")
	g = binary.LittleEndian.AppendUint32(g, 3)
	g = binary.LittleEndian.AppendUint64(g, 1)
	g = binary.LittleEndian.AppendUint64(g, 0)
	g = ggufString(g, "w")
	g = binary.LittleEndian.AppendUint32(g, 1)
	g = binary.LittleEndian.AppendUint64(g, row)
	g = binary.LittleEndian.AppendUint32(g, typ)
	g = binary.LittleEndian.AppendUint64(g, 0)
	for len(g)%32 != 0 {
		g = append(g, 0)
	}
	return append(g, make([]byte, data)...)
}

func TestGGUFTensorSizes(t *testing.T) {
	for name, tc := range map[string]struct {
		file []byte
		ok   bool
	}{
		"F32 that fits":        {tensorGGUF(0, 8, 32), true},
		"F32 one short":        {tensorGGUF(0, 8, 31), false},
		"Q4_0 one block":       {tensorGGUF(2, 32, 18), true},
		"Q4_0 part of a block": {tensorGGUF(2, 33, 64), false},
		"impossible size":      {tensorGGUF(0, 1<<63, 32), false},
		"unknown type":         {tensorGGUF(99, 1<<40, 1), true},
	} {
		if err := checkGGUF(bytes.NewReader(tc.file), int64(len(tc.file))); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTemplates(t *testing.T) {
	for _, ok := range []string{
		"", "plain { text } __class__", `{% for m in messages %}{{ '<|im_start|>' + m['role'] }}{% endfor %}`,
		`{# __class__ in a comment #}{{ "}}" }}`, `{{ '<|python_tag|>' }}{% if x %}{% endif %}`,
	} {
		if err := checkTemplate(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		`{{ x.__class__ }}`, `{% for c in ().__class__.__base__.__subclasses__() %}{% endfor %}`,
		`{{ x['__cla' 'ss__'] }}`, `{{ x['__cla' ~ 'ss__'] }}`, `{{ x['\x5f\x5fclass\x5f\x5f'] }}`,
		`{{ x|attr('a') }}`, `{{ "}}" + x.__globals__ }}`, `{{ unclosed`, `{% if "%}" `,
	} {
		if checkTemplate(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestConfigFiles(t *testing.T) {
	dir := t.TempDir()
	for i, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"config.json", `{"model_type":"qwen2","architectures":["Qwen2ForCausalLM"],"x":1}`, true},
		{"config.json", `[]`, false},
		{"config.json", `{"architectures":"Qwen"}`, false},
		{"tokenizer.json", `{"model":{"type":"BPE"},"added_tokens":[{"id":1}]}`, true},
		{"tokenizer.json", `{"added_tokens":{}}`, false},
		{"tokenizer_config.json", `{"chat_template":"{{ messages }}"}`, true},
		{"tokenizer_config.json", `{"chat_template":[{"name":"d","template":"{{ x.__class__ }}"}]}`, false},
		{"chat_template.json", `{"chat_template":"{{ x.__class__ }}"}`, false},
		{"chat_template.jinja", `{{ x.__class__ }}`, false},
		{"vocab.json", `[1]`, true},
	} {
		p := filepath.Join(dir, strconv.Itoa(i), tc.name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := CheckHeader(p); (err == nil) != tc.ok {
			t.Errorf("%s %s: %v", tc.name, tc.body, err)
		}
	}
}

func FuzzTemplate(f *testing.F) {
	f.Add(`{% if a %}{{ "x" }}{# c #}{% endif %}`)
	f.Fuzz(func(t *testing.T, s string) { checkTemplate(s) })
}
