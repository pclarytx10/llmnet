package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The JSON files a runtime reads to build a model. Only the fields whose type
// the runtimes rely on are held to it; unknown fields are left alone.

func object(b []byte) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return nil, errors.New("not a JSON object")
	}
	return m, nil
}

// field decodes m[name] into v, if it is there and not null.
func field(m map[string]json.RawMessage, name string, v any) error {
	raw, ok := m[name]
	if !ok || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%q is not the type it should be", name)
	}
	return nil
}

func checkConfig(b []byte) error {
	m, err := object(b)
	if err != nil {
		return fmt.Errorf("config.json: %w", err)
	}
	var kind string
	var architectures []string
	if err := errors.Join(field(m, "model_type", &kind), field(m, "architectures", &architectures)); err != nil {
		return fmt.Errorf("config.json: %w", err)
	}
	return nil
}

func checkTokenizer(b []byte) error {
	m, err := object(b)
	if err != nil {
		return fmt.Errorf("tokenizer.json: %w", err)
	}
	var model map[string]json.RawMessage
	var added []map[string]json.RawMessage
	if err := errors.Join(field(m, "model", &model), field(m, "added_tokens", &added)); err != nil {
		return fmt.Errorf("tokenizer.json: %w", err)
	}
	return nil
}

// checkTemplateField checks the chat_template of a tokenizer_config.json or
// chat_template.json: one template, or a list of named ones.
func checkTemplateField(b []byte) error {
	m, err := object(b)
	if err != nil {
		return err
	}
	raw, ok := m["chat_template"]
	if !ok || string(raw) == "null" {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return checkTemplate(one)
	}
	var many []struct {
		Name     string `json:"name"`
		Template string `json:"template"`
	}
	if err := json.Unmarshal(raw, &many); err != nil {
		return errors.New(`"chat_template" is not the type it should be`)
	}
	for _, t := range many {
		if err := checkTemplate(t.Template); err != nil {
			return err
		}
	}
	return nil
}

// A chat template is a program the runtime runs on every message, and a
// runtime that doesn't sandbox it can be taken over by it (CVE-2024-34359).
// These are the ways such templates reach out of the template language: the
// names Python marks with two underscores, however spelled, and the attr
// filter. It is a list of known tricks, not a proof that a template is safe.
var escape = regexp.MustCompile(`__[A-Za-z]+__|\|\s*attr\b|\\(x5[fF]|u005[fF]|137|N\{LOW LINE\})`)

// checkTemplate checks that every Jinja tag closes and that none reaches for
// Python's internals. Text outside tags is only ever printed.
func checkTemplate(s string) error {
	for {
		i := strings.IndexByte(s, '{')
		if i < 0 || i+1 >= len(s) {
			return nil
		}
		var end string
		switch s[i+1] {
		case '{':
			end = "}}"
		case '%':
			end = "%}"
		case '#':
			end = "#}"
		default:
			s = s[i+1:]
			continue
		}
		s = s[i+2:]
		n := closing(s, end)
		if n < 0 {
			return errors.New("chat template: a tag isn't closed")
		}
		tag := s[:n]
		s = s[n+2:]
		// Adjacent strings are one string to Jinja: "__cla" "ss__".
		if end != "#}" && (escape.MatchString(tag) || escape.MatchString(joinStrings.ReplaceAllString(tag, ""))) {
			return errors.New("chat template: it reaches for Python internals, which a chat template has no need of")
		}
	}
}

var joinStrings = regexp.MustCompile(`["']\s*[~+]?\s*["']`)

// closing finds end in a tag's body, passing over quoted strings. A comment
// has no strings.
func closing(s, end string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case end != "#}" && (c == '"' || c == '\''):
			quote = c
		case strings.HasPrefix(s[i:], end):
			return i
		}
	}
	return -1
}
