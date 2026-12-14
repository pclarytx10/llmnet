package daemon

import (
	"errors"
	"time"

	"github.com/pclarytx10/llmnet/internal/store"
)

// Limits are per uid, the only thing about a caller that the daemon can rely
// on. A process name or client label is whatever the caller says.
const (
	// maxPendingPerUser leaves room for another user's request among the
	// maxPending that can wait at once.
	maxPendingPerUser = 3
	// maxPerHour stops cancel-and-ask-again from raising prompt after prompt.
	maxPerHour = 20
	// maxChecksPerHour bounds how often one user can have the daemon ask
	// Hugging Face about files, which happens before a request is recorded and
	// is not remembered when the answer is no.
	maxChecksPerHour = 30
	// maxPrompts is how often one job can open the approval dialog.
	maxPrompts = 3
	// readQuiet is how long a repeated read stays out of the audit log, so
	// that polling doesn't fill it.
	readQuiet = time.Minute
)

var (
	ErrRate          = errors.New("too many install requests in the last hour; try again later")
	ErrAskedTooOften = errors.New("the approval dialog has been shown too often for this job; deny it, or approve it as root")
)

// underRate records a new request by uid, or reports that it has made too
// many. It is called with m.mu held.
func (m *Manager) underRate(uid int) error {
	return m.count(m.submitted, uid, maxPerHour)
}

// count adds one to uid's tally for the last hour, unless it is full.
func (m *Manager) count(tally map[int][]time.Time, uid, limit int) error {
	now := m.opts.Now()
	recent := tally[uid][:0]
	for _, t := range tally[uid] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	if len(recent) >= limit {
		tally[uid] = recent
		return ErrRate
	}
	tally[uid] = append(recent, now)
	return nil
}

// Models lists what is installed, and notes who asked.
func (m *Manager) Models(c Caller) ([]store.Receipt, error) {
	m.Read("list_models", "", c)
	return m.opts.Store.List()
}

// Model is one installed model's directory and receipt.
func (m *Manager) Model(id string, c Caller) (string, *store.Receipt, error) {
	dir, r, err := m.opts.Store.Path(id)
	what := "get_model"
	if err == nil {
		what += " " + r.ModelID
	}
	m.Read(what, "", c)
	if err != nil {
		return "", nil, err
	}
	// A model can lose its approval after it was installed.
	rules, err := m.opts.Rules()
	if err != nil {
		return "", nil, err
	}
	if err := rules.Allows(r.ModelID); err != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.audit("get_model_refused "+r.ModelID, nil, c, err.Error())
		return "", nil, err
	}
	return dir, r, nil
}

// Read notes in the audit log that a caller looked at jobs: what it called,
// and the job if it named one that exists.
func (m *Manager) Read(what, id string, c Caller) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.jobs[id]
	if r == nil {
		id = ""
	}
	type key struct {
		uid              int
		client, what, id string
	}
	k := key{c.UID, c.Client, what, id}
	now := m.opts.Now()
	if last, ok := m.reads[k]; ok && now.Sub(last) < readQuiet {
		return
	}
	m.reads[k] = now
	m.audit("read", r, c, what)
}
