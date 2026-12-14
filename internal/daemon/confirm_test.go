package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/trust"
	"github.com/pclarytx10/llmnet/internal/upstream"
)

// confirmWith makes upstream answer err, and the policy allow what allow says
// at the time.
func (e *env) confirmWith(err error, allow *bool, asked *int) {
	e.opts.Confirm = func(context.Context, string, string, []modelid.File) error {
		*asked++
		return err
	}
	witnesses := e.opts.Witnesses
	e.opts.Rules = func() (*trust.Rules, error) {
		return &trust.Rules{Witnesses: witnesses, Licenses: []string{"*"}, MinTier: "mirror_attested", AllowUnconfirmed: *allow}, nil
	}
}

func TestMismatchIsRefusedWhateverThePolicy(t *testing.T) {
	e, allow, asked := newEnv(t), true, 0
	e.confirmWith(fmt.Errorf("%w: a large file differs", upstream.ErrMismatch), &allow, &asked)
	m := e.open()
	_, err := m.Submit(Request{Manifest: e.manifest(nil)}, me)
	if !errors.Is(err, trust.ErrRefused) || !errors.Is(err, upstream.ErrMismatch) {
		t.Fatal(err)
	}
	if len(m.List()) != 0 {
		t.Fatal("a refused model is waiting for approval")
	}
}

func TestNoAnswerNeedsThePolicy(t *testing.T) {
	e, allow, asked := newEnv(t), false, 0
	e.confirmWith(fmt.Errorf("%w: no connection", upstream.ErrUnavailable), &allow, &asked)
	m := e.open()
	if _, err := m.Submit(Request{Manifest: e.manifest(nil)}, me); !errors.Is(err, trust.ErrRefused) ||
		!strings.Contains(err.Error(), "allow_unconfirmed_upstream") {
		t.Fatal(err)
	}

	allow = true
	j := e.submit(m, e.manifest(nil))
	if j.Unconfirmed == "" || !strings.Contains(j.UpstreamLine(), "NOT confirmed") {
		t.Fatalf("the person isn't told: %+v", j)
	}
	// Turning the policy off again stops a job that is still waiting.
	allow = false
	if _, err := m.Approve(j.ID, j.ModelID, me); !errors.Is(err, trust.ErrRefused) {
		t.Fatal("approved without confirmation:", err)
	}
}

func TestConfirmedOnce(t *testing.T) {
	e, allow, asked := newEnv(t), false, 0
	e.confirmWith(nil, &allow, &asked)
	m := e.open()
	j := e.submit(m, e.manifest(nil))
	e.submit(m, e.manifest(nil))
	if asked != 1 || j.Unconfirmed != "" || !strings.Contains(j.UpstreamLine(), "confirmed by Hugging Face") {
		t.Fatalf("asked %d times: %+v", asked, j)
	}
}
