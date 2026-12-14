package daemonapi

import (
	"strings"
	"testing"
)

func TestModeStatesItsLimit(t *testing.T) {
	for system, want := range map[bool][]string{
		false: {"standard", "Standard mode", "can run programs as you: it can approve"},
		true:  {"higher_security", "Higher-security mode", "root"},
	} {
		m := modeFor(system)
		got := m.Name + " " + m.Sentence()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("system %v: %q lacks %q", system, got, w)
			}
		}
	}
}
