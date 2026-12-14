package store

import (
	"bytes"
	"encoding/binary"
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
