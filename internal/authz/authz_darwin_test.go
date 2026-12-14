//go:build cgo

package authz

import (
	"strings"
	"testing"
)

// These show no dialog and change nothing.
func TestCheckRightRefusesOtherDefinitions(t *testing.T) {
	// A right nobody defined, and one of the system's that admits a group.
	for _, right := range []string{"org.llmnet.test.no-such-right", "system.preferences"} {
		if err := checkRight(right); err == nil || !strings.Contains(err.Error(), right) {
			t.Errorf("%s: %v", right, err)
		}
	}
}

func TestNewMakesAForm(t *testing.T) {
	form, free, err := New()
	if err != nil {
		t.Skip("no authorization service here:", err)
	}
	defer free()
	if len(form) != FormSize {
		t.Fatalf("form is %d bytes", len(form))
	}
}
