package daemon

import (
	"errors"
	"testing"
	"time"

	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/registry"
	"github.com/pclarytx10/llmnet/internal/trust"
)

// approve puts a registry approving ids in force for e.
func (e *env) approve(ids ...string) {
	l := &registry.List{Version: 1, Issued: time.Now(), Expires: time.Now().Add(time.Hour)}
	for _, id := range ids {
		l.Models = append(l.Models, registry.Model{ModelID: id})
	}
	witnesses := e.opts.Witnesses
	e.current.Store(&trust.Rules{Witnesses: []openface.Witness(witnesses), Licenses: []string{"*"},
		MinTier: "mirror_attested", Registry: &registry.Installed{List: l}})
}

func TestRegistry(t *testing.T) {
	e := newEnv(t)
	e.opts.Rules = func() (*trust.Rules, error) { return e.current.Load(), nil }
	e.approve()
	m := e.open()
	manifest := e.manifest(nil)
	if _, err := m.Submit(Request{Manifest: manifest}, me); !errors.Is(err, trust.ErrRefused) {
		t.Fatal("unapproved request:", err)
	}
	v, err := func() (*openface.Attested, error) {
		man, err := openface.Parse(manifest)
		if err != nil {
			return nil, err
		}
		return openface.Verify(man, e.opts.Witnesses, nil)
	}()
	if err != nil {
		t.Fatal(err)
	}

	// Withdrawn between the request and the approval.
	e.approve(v.ModelID)
	j := e.submit(m, manifest)
	e.approve()
	if _, err := m.Approve(j.ID, j.ModelID, me); !errors.Is(err, trust.ErrRefused) {
		t.Fatal("approval of a withdrawn model:", err)
	}
	if n := e.fetches.Load(); n != 0 {
		t.Fatal("downloaded", n)
	}

	e.approve(v.ModelID)
	if _, err := m.Approve(j.ID, j.ModelID, me); err != nil {
		t.Fatal(err)
	}
	if done := wait(t, m, j.ID); done.State != StateInstalled {
		t.Fatalf("job %+v", done)
	}
	if _, _, err := m.Model(j.ModelID, me); err != nil {
		t.Fatal(err)
	}

	// Withdrawn after install: no more paths, but it can still be removed.
	e.approve()
	if dir, _, err := m.Model(j.ModelID, me); !errors.Is(err, trust.ErrRefused) || dir != "" {
		t.Fatal("path of a withdrawn model:", dir, err)
	}
	if _, err := m.SubmitRemove(j.ModelID, me); err != nil {
		t.Fatal(err)
	}
}
