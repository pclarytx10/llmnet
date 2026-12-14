// Package daemon is the core of llmnetd: install jobs that do nothing until a
// person approves them.
//
// Every caller is treated as possibly an agent (design decision D6). So a
// caller can ask for an install, but it can't choose whose signature counts or
// where the bytes come from: the daemon trusts only its own witness list and
// downloads only from sources named in the signed manifest.
//
// The package has no network API of its own. Whatever exposes it must keep
// Approve out of reach of MCP.
package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
	"github.com/pclarytx10/llmnet/internal/upstream"
)

// State is where a job is. Only Approve moves a job out of StatePending
// towards a download.
type State string

const (
	StatePending     State = "pending_approval"
	StateDownloading State = "downloading"
	StateInstalling  State = "installing"
	StateInstalled   State = "installed"
	StateFailed      State = "failed"
	StateDenied      State = "denied"
	StateExpired     State = "expired"
	StateCancelled   State = "cancelled"
	StateRemoving    State = "removing"
	StateRemoved     State = "removed"
)

// What an approved job does. A job with no kind is an install.
const (
	KindInstall = ""
	KindRemove  = "remove"
)

func (s State) active() bool {
	return s == StatePending || s == StateDownloading || s == StateInstalling || s == StateRemoving
}

const (
	// ApprovalTTL is how long a request waits for a person.
	ApprovalTTL = 10 * time.Minute
	// maxPending stops a caller from burying one request under many.
	maxPending = 5
	// maxInput bounds a manifest or .torrent file.
	maxInput = 16 << 20
)

// Caller is who asked, for the audit log. It never affects what is allowed.
type Caller struct {
	UID     int    `json:"uid"`
	Process string `json:"process,omitempty"`
	Client  string `json:"client,omitempty"` // "cli" or "mcp", as the client says
}

// self is the caller recorded for what the daemon does on its own. A zero
// Caller would read as root.
func self() Caller { return Caller{UID: os.Getuid(), Process: "llmnetd"} }

// Request asks to install one model.
type Request struct {
	Manifest []byte // OpenFace manifest JSON
	Torrent  []byte // optional .torrent; must match the manifest's infohash
	Local    bool   // the caller will send the files
}

// Job is one install request. The fields shown to a person all come from the
// verified manifest.
type Job struct {
	ID       string `json:"id"`
	Kind     string `json:"kind,omitempty"`
	Code     string `json:"code"` // short code shown when approving
	State    State  `json:"state"`
	ModelID  string `json:"model_id"`
	Name     string `json:"name"`
	Tier     string `json:"tier"`
	Signer   string `json:"signer"`
	Upstream string `json:"upstream,omitempty"`
	// Unconfirmed says why Hugging Face could not be asked about the files;
	// empty means it confirmed them.
	Unconfirmed string `json:"unconfirmed,omitempty"`
	// Local says the files come from the user who asked, not the network.
	Local     bool      `json:"local,omitempty"`
	License   string    `json:"license,omitempty"`
	SizeBytes int64     `json:"size_bytes"`
	FileCount int       `json:"file_count"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	Done      int64     `json:"done_bytes"`
	Total     int64     `json:"total_bytes"`
	Path      string    `json:"path,omitempty"`
	Error     string    `json:"error,omitempty"`
}

// record is what is kept on disk. The signed input is kept rather than the
// verified result, so it is verified again after a restart.
type record struct {
	Job
	Submitter int    `json:"submitter"` // uid that asked
	Manifest  []byte `json:"manifest"`
	Torrent   []byte `json:"torrent,omitempty"`
}

// Options configure a Manager.
type Options struct {
	StateDir  string
	Store     *store.Store
	Witnesses []openface.Witness // used when Rules is nil; default OpenFace's pinned keys
	// Rules returns the trust list and policy in force. It is read for every
	// request, approval and download, so changes apply without a restart.
	Rules func() (*trust.Rules, error)
	Fetch Fetcher // default: the BitTorrent back end
	// Confirm checks signed files against their upstream commit, returning
	// upstream.ErrMismatch or upstream.ErrUnavailable. Default: Hugging Face.
	Confirm func(ctx context.Context, repo, revision string, files []modelid.File) error
	// Ask, if set, puts a waiting job to the person at the desktop. It must
	// return when ctx ends. Its answer approves a job, so leave it nil unless
	// only a person can give it.
	Ask func(ctx context.Context, j Job) (Answer, error)
	Now func() time.Time
}

// Manager owns the install jobs.
type Manager struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	slot   chan struct{} // one download at a time
	prompt sync.Mutex    // one approval dialog at a time

	asks chan string // waiting jobs to ask about

	// Guarded by mu; they start afresh with the daemon.
	submitted map[int][]time.Time // new requests by uid
	checked   map[int][]time.Time // upstream checks by uid
	prompts   map[string]int      // approval dialogs shown per job
	confirmed map[string]bool     // model ID and commit that upstream agreed on
	reads     map[any]time.Time   // reads recently logged

	mu      sync.Mutex
	jobs    map[string]*record
	cancels map[string]context.CancelFunc // approved jobs that are running

	uploading map[string]bool // local jobs whose files are arriving
}

var (
	ErrNotFound   = errors.New("no such job")
	ErrNotPending = errors.New("job is not waiting for approval")
	ErrMismatch   = errors.New("approval names a different model")
	ErrBusy       = errors.New("too many requests are already waiting for approval")
	ErrNotRunning = errors.New("job is not waiting or downloading, so it can't be cancelled")

	ErrNoSpace      = errors.New("not enough disk space")
	ErrNotInstalled = errors.New("that model is not installed")
	ErrOtherJob     = errors.New("another request for this model is already waiting or running")

	ErrPrompting = errors.New("an approval dialog is already open; answer it first")

	errCancelled = errors.New("cancelled")
)

// Open loads the jobs in o.StateDir and resumes any that were approved.
func Open(o Options) (*Manager, error) {
	if o.Store == nil || o.StateDir == "" {
		return nil, errors.New("a state directory and a store are required")
	}
	if o.Witnesses == nil {
		o.Witnesses = openface.DefaultWitnesses
	}
	if o.Fetch == nil {
		o.Fetch = Torrent
	}
	if o.Confirm == nil {
		o.Confirm = upstream.Client{}.Check
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	for _, d := range []string{"jobs", "quarantine"} {
		if err := os.MkdirAll(filepath.Join(o.StateDir, d), 0o700); err != nil {
			return nil, err
		}
	}
	if err := os.Chmod(o.StateDir, 0o700); err != nil {
		return nil, err
	}
	if o.Rules == nil {
		witnesses := o.Witnesses
		o.Rules = func() (*trust.Rules, error) {
			return &trust.Rules{Witnesses: witnesses, Licenses: []string{"*"}, MinTier: "mirror_attested"}, nil
		}
	}
	m := &Manager{opts: o, slot: make(chan struct{}, 1), asks: make(chan string, 64),
		submitted: map[int][]time.Time{}, checked: map[int][]time.Time{}, prompts: map[string]int{}, confirmed: map[string]bool{}, reads: map[any]time.Time{}, uploading: map[string]bool{}, jobs: map[string]*record{}, cancels: map[string]context.CancelFunc{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	if err := m.load(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startAsking()
	return m, nil
}

// Close stops downloads. Approved jobs resume at the next Open.
func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
}

func (m *Manager) load() error {
	paths, err := filepath.Glob(filepath.Join(m.opts.StateDir, "jobs", "*.json"))
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		r := &record{}
		if err := json.Unmarshal(b, r); err != nil || r.ID+".json" != filepath.Base(p) {
			return fmt.Errorf("damaged job file %s", p)
		}
		m.jobs[r.ID] = r
		// A local job that was still receiving waits to be sent its files.
		if r.State == StateDownloading && !r.Local || r.State == StateInstalling || r.State == StateRemoving {
			m.start(r.ID)
		}
	}
	return nil
}

// Submit verifies a request and records it as waiting for approval. Nothing
// is downloaded. Asking again for a model with a live job returns that job.
func (m *Manager) Submit(req Request, c Caller) (Job, error) {
	v, err := m.verify(req.Manifest, req.Torrent)
	if err != nil {
		detail := err.Error()
		var u unusualError
		if errors.As(err, &u) {
			detail = u.err.Error()
		}
		m.audit("submit_refused", nil, c, detail)
		return Job{}, err
	}

	unconfirmed, err := m.confirm(v.attested, c.UID)
	if err != nil {
		m.audit("submit_refused", nil, c, err.Error())
		return Job{}, err
	}

	return m.add(Job{
		Unconfirmed: unconfirmed, Local: req.Local,
		ModelID: v.attested.ModelID, Name: v.attested.RepoID, Tier: v.attested.Tier,
		Signer: "witness " + v.attested.Witness, Upstream: v.attested.Upstream,
		License: v.attested.License, SizeBytes: v.size, FileCount: len(v.attested.Files),
	}, req, c, func() error {
		if _, _, err := m.opts.Store.Path(v.attested.ModelID); err == nil {
			return store.ErrAlreadyInstalled
		}
		rules, err := m.opts.Rules()
		if err != nil {
			return err
		}
		return m.room(rules, v.size)
	})
}

// confirm asks upstream about a mirror-attested model, before a person is
// asked. It returns why there was no answer, if the policy lets that pass.
func (m *Manager) confirm(a *openface.Attested, uid int) (string, error) {
	key := a.ModelID + " " + a.Upstream
	m.mu.Lock()
	done := m.confirmed[key]
	var limited error
	if !done {
		limited = m.count(m.checked, uid, maxChecksPerHour)
	}
	m.mu.Unlock()
	if done || limited != nil {
		return "", limited
	}
	err := m.opts.Confirm(m.ctx, a.RepoID, a.Revision, a.Files)
	switch {
	case err == nil:
		m.mu.Lock()
		defer m.mu.Unlock()
		m.confirmed[key] = true
		return "", nil
	case !errors.Is(err, upstream.ErrUnavailable):
		return "", fmt.Errorf("%w: %w", trust.ErrRefused, err)
	}
	rules, rerr := m.opts.Rules()
	if rerr != nil {
		return "", rerr
	}
	if !rules.AllowUnconfirmed {
		return "", fmt.Errorf("%w: %w. To install on the witness's word alone, a person can set allow_unconfirmed_upstream = true in policy.toml", trust.ErrRefused, err)
	}
	return err.Error(), nil
}

// UpstreamLine is the upstream commit and whether it confirmed the files, for
// the person deciding.
func (j Job) UpstreamLine() string {
	switch {
	case j.Upstream == "":
		return ""
	case j.Unconfirmed != "":
		return j.Upstream + " (NOT confirmed: " + j.Unconfirmed + ")"
	}
	return j.Upstream + " (file hashes confirmed by Hugging Face)"
}

// SubmitRemove records a request to remove an installed model, waiting for
// approval like an install: an agent must not be able to delete what a person
// approved.
func (m *Manager) SubmitRemove(modelID string, c Caller) (Job, error) {
	_, r, err := m.opts.Store.Path(modelID)
	if err != nil {
		m.audit("submit_refused", nil, c, "remove: "+err.Error())
		return Job{}, ErrNotInstalled
	}
	j := Job{Kind: KindRemove, ModelID: r.ModelID, Tier: r.Tier, SizeBytes: r.SizeBytes, FileCount: len(r.Files)}
	// A receipt written by `llmnet install` wasn't checked the way a request is.
	if plain(r.Name) {
		j.Name = r.Name
	}
	if plain(r.License) {
		j.License = r.License
	}
	if j.Name == "" {
		j.Name = "model-" + r.ModelID[:12]
	}
	if plain(strings.ReplaceAll(r.Signer, " ", "")) {
		j.Signer = r.Signer
	}
	return m.add(j, Request{}, c, func() error { return nil })
}

// add records a verified job as waiting. check is run with m.mu held, once it
// is known that no live job already covers it.
func (m *Manager) add(j Job, req Request, c Caller, check func() error) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending, own := 0, 0
	for _, r := range m.jobs {
		m.expire(r)
		if r.ModelID == j.ModelID && r.State.active() {
			if r.Kind != j.Kind {
				return Job{}, ErrOtherJob
			}
			m.audit("submit_repeat", r, c, "")
			return r.Job, nil
		}
		if r.State == StatePending {
			pending++
			if r.Submitter == c.UID {
				own++
			}
		}
	}
	if pending >= maxPending || own >= maxPendingPerUser {
		m.audit("submit_refused", nil, c, ErrBusy.Error())
		return Job{}, ErrBusy
	}
	if err := check(); err != nil {
		return Job{}, err
	}
	if err := m.underRate(c.UID); err != nil {
		m.audit("submit_refused", nil, c, err.Error())
		return Job{}, err
	}

	var id [8]byte
	rand.Read(id[:])
	now := m.opts.Now().UTC().Truncate(time.Second)
	j.ID, j.Code, j.State = hex.EncodeToString(id[:]), newCode(), StatePending
	j.Created, j.Expires = now, now.Add(ApprovalTTL)
	r := &record{Job: j, Submitter: c.UID, Manifest: req.Manifest, Torrent: req.Torrent}
	action := "submit"
	if j.Kind == KindRemove {
		action = "submit_remove"
	}
	if err := m.audit(action, r, c, ""); err != nil {
		return Job{}, err
	}
	if err := m.save(r); err != nil {
		return Job{}, err
	}
	m.jobs[r.ID] = r
	m.queue(r.ID)
	return r.Job, nil
}

// Approve records a person's approval of one job and one model, and starts
// the download. The caller of this method is responsible for having asked a
// person.
func (m *Manager) Approve(id, modelID string, c Caller) (Job, error) {
	return m.decide(id, c, "approve", func(r *record) error {
		if err := m.approvable(r, modelID); err != nil {
			return err
		}
		r.State = StateDownloading
		if r.Kind == KindRemove {
			r.State = StateRemoving
		}
		return nil
	})
}

// approvable reports why a waiting job can't be approved as modelID.
func (m *Manager) approvable(r *record, modelID string) error {
	if r.ModelID != modelID {
		return ErrMismatch
	}
	if r.Kind == KindRemove {
		return nil // policy limits what comes in, not what goes
	}
	// The rules may have changed since the request.
	rules, err := m.opts.Rules()
	if err != nil {
		return err
	}
	if r.Unconfirmed != "" && !rules.AllowUnconfirmed {
		return fmt.Errorf("%w: Hugging Face never confirmed these files", trust.ErrRefused)
	}
	if err := m.room(rules, r.SizeBytes); err != nil {
		return err
	}
	return rules.Check(r.ModelID, r.Tier, r.License, r.SizeBytes)
}

// ApproveAsking is Approve for a caller that can't approve by itself: ask puts
// the job to a person and returns nil only if they approved it. The job is
// checked before they are asked, and again by Approve afterwards, since it may
// have expired or been cancelled while they decided.
//
// Only one person is asked at a time, so that requests can't stack dialogs.
func (m *Manager) ApproveAsking(id, modelID string, c Caller, ask func(Job) error) (Job, error) {
	if !m.prompt.TryLock() {
		return Job{}, ErrPrompting
	}
	defer m.prompt.Unlock()

	m.mu.Lock()
	r, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return Job{}, ErrNotFound
	}
	m.expire(r)
	err := ErrNotPending
	if r.State == StatePending {
		if err = m.approvable(r, modelID); err == nil && m.prompts[id] >= maxPrompts {
			err = ErrAskedTooOften
		}
		if err == nil {
			m.prompts[id]++
			err = m.audit("prompt", r, c, "")
		}
	}
	j := r.Job
	if err != nil {
		m.audit("approve_refused", r, c, err.Error())
	}
	m.mu.Unlock()
	if err != nil {
		return j, err
	}

	if err := ask(j); err != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.audit("approve_refused", m.jobs[id], c, err.Error())
		return j, err
	}
	return m.Approve(id, modelID, c)
}

// Deny refuses a waiting job.
func (m *Manager) Deny(id string, c Caller) (Job, error) {
	return m.decide(id, c, "deny", func(r *record) error {
		r.State = StateDenied
		return nil
	})
}

func (m *Manager) decide(id string, c Caller, action string, change func(*record) error) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	m.expire(r)
	err := ErrNotPending
	if r.State == StatePending {
		next := *r
		if err = change(&next); err == nil {
			// No unlogged approvals: if the log or the job file can't be
			// written, the job stays as it was.
			if err = m.audit(action, r, c, ""); err == nil {
				err = m.save(&next)
			}
			if err == nil {
				*r = next
				if r.State == StateDownloading && !r.Local || r.State == StateRemoving {
					m.start(r.ID)
				}
				return r.Job, nil
			}
		}
	}
	m.audit(action+"_refused", r, c, err.Error())
	return r.Job, err
}

// Cancel stops a job that is waiting for approval or downloading. It needs no
// approval: it only ever installs less.
func (m *Manager) Cancel(id string, c Caller) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	m.expire(r)
	if r.State != StatePending && r.State != StateDownloading {
		m.audit("cancel_refused", r, c, ErrNotRunning.Error())
		return r.Job, ErrNotRunning
	}
	next := *r
	next.State = StateCancelled
	if err := m.audit("cancel", r, c, ""); err != nil {
		return r.Job, err
	}
	if err := m.save(&next); err != nil {
		return r.Job, err
	}
	*r = next
	if stop := m.cancels[id]; stop != nil {
		stop()
	} else if r.Local {
		os.RemoveAll(m.quarantine(id))
	}
	return r.Job, nil
}

// Submitter is the uid that asked for a job.
func (m *Manager) Submitter(id string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.jobs[id]
	if !ok {
		return 0, ErrNotFound
	}
	return r.Submitter, nil
}

// Get returns one job.
func (m *Manager) Get(id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	m.expire(r)
	return r.Job, nil
}

// List returns all jobs, newest first.
func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Job{}
	for _, r := range m.jobs {
		m.expire(r)
		out = append(out, r.Job)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// expire is called with m.mu held.
func (m *Manager) expire(r *record) {
	if r.State == StatePending && !m.opts.Now().Before(r.Expires) {
		r.State = StateExpired
		m.save(r)
	}
}

// update changes a job with m.mu taken.
func (m *Manager) update(id string, change func(*record)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.jobs[id]; ok {
		change(r)
		m.save(r)
	}
}

// start runs an approved job. It is called with m.mu held.
func (m *Manager) start(id string) {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancels[id] = cancel
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			cancel()
			m.mu.Lock()
			delete(m.cancels, id)
			m.mu.Unlock()
		}()
		select {
		case m.slot <- struct{}{}:
			defer func() { <-m.slot }()
		case <-ctx.Done():
			return
		}
		err := m.run(ctx, id)
		if m.ctx.Err() != nil {
			return // shutting down; the job resumes later
		}
		if ctx.Err() != nil || errors.Is(err, errCancelled) {
			os.RemoveAll(m.quarantine(id))
			return
		}
		if err != nil {
			os.RemoveAll(m.quarantine(id))
			m.update(id, func(r *record) {
				var u unusualError
				r.State, r.Error = StateFailed, err.Error()
				detail := r.Error
				if errors.As(err, &u) {
					detail = u.err.Error() // the log keeps what callers aren't told
				}
				m.audit("failed", r, self(), detail)
			})
		}
	}()
}

// run downloads and installs an approved job.
func (m *Manager) run(ctx context.Context, id string) error {
	m.mu.Lock()
	r := *m.jobs[id]
	m.mu.Unlock()
	if r.State == StateCancelled {
		return errCancelled
	}
	if r.Kind == KindRemove {
		if err := m.opts.Store.Remove(r.ModelID); err != nil {
			return fmt.Errorf("remove: %w", err)
		}
		m.update(id, func(r *record) {
			r.State = StateRemoved
			m.audit("removed", r, self(), "")
		})
		return nil
	}

	v, err := m.verify(r.Manifest, r.Torrent)
	if err != nil {
		return err
	}
	if v.attested.ModelID != r.ModelID {
		return ErrMismatch
	}
	installed := func(path string) {
		m.update(id, func(r *record) {
			r.State, r.Path = StateInstalled, path
			m.audit("installed", r, self(), "")
		})
	}
	if path, _, err := m.opts.Store.Path(r.ModelID); err == nil {
		installed(path) // stopped after installing, before recording it
		return nil
	}

	quarantine := m.quarantine(id)
	dir := quarantine // where Upload put a local job's files
	if !r.Local {
		// Others may have been installed while this one waited.
		rules, err := m.opts.Rules()
		if err != nil {
			return err
		}
		if err := m.room(rules, r.SizeBytes); err != nil {
			return err
		}
		v.source.MaxRate = rules.MaxRate
		v.source.Report = func(what string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.audit("bad_source", &r, self(), what)
		}
		dir, err = m.opts.Fetch(ctx, v.source, quarantine, func(done, total int64) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if r, ok := m.jobs[id]; ok {
				r.Done, r.Total = done, total
			}
		})
		if err != nil {
			return unrepeatable(v.attested.Files, fmt.Errorf("download: %w", err))
		}
	}
	// Past this point the job can't be cancelled.
	cancelled := false
	m.update(id, func(r *record) {
		if cancelled = r.State == StateCancelled; !cancelled {
			r.State = StateInstalling
		}
	})
	if cancelled {
		return errCancelled
	}
	// Approval may have been withdrawn while it downloaded.
	rules, err := m.opts.Rules()
	if err != nil {
		return err
	}
	if err := rules.Allows(v.attested.ModelID); err != nil {
		return err
	}
	path, err := m.opts.Store.Install(dir, store.Receipt{
		ModelID: v.attested.ModelID, Tier: v.attested.Tier, Source: "openface",
		Name: v.attested.RepoID, Revision: v.attested.Revision, Upstream: v.attested.Upstream,
		Signer: r.Signer, License: v.attested.License, Files: v.attested.Files,
	})
	if err != nil && !errors.Is(err, store.ErrAlreadyInstalled) {
		return unrepeatable(v.attested.Files, fmt.Errorf("install: %w", err))
	}
	os.RemoveAll(quarantine)
	installed(path)
	return nil
}

func (m *Manager) quarantine(id string) string {
	return filepath.Join(m.opts.StateDir, "quarantine", id)
}

func (m *Manager) save(r *record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	p := filepath.Join(m.opts.StateDir, "jobs", r.ID+".json")
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// audit appends one line to the audit log.
func (m *Manager) audit(action string, r *record, c Caller, detail string) error {
	e := struct {
		Time    time.Time `json:"time"`
		Action  string    `json:"action"`
		Job     string    `json:"job,omitempty"`
		ModelID string    `json:"model_id,omitempty"`
		Caller  Caller    `json:"caller"`
		Detail  string    `json:"detail,omitempty"`
	}{Time: m.opts.Now().UTC(), Action: action, Caller: c, Detail: detail}
	if r != nil {
		e.Job, e.ModelID = r.ID, r.ModelID
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(m.opts.StateDir, "audit.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("audit log: %w", err)
	}
	_, werr := f.Write(append(b, '\n'))
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("audit log: %w", err)
	}
	return nil
}

// unusualError stands in for an error that might quote a file name written to
// be read by an agent.
type unusualError struct{ err error }

func (unusualError) Error() string {
	return "refused or failed; a file name has unexpected characters, so it isn't repeated here (the audit log has the details)"
}

func (u unusualError) Unwrap() error { return u.err }

func unrepeatable(files []modelid.File, err error) error {
	if modelid.PlainPaths(files) {
		return err
	}
	return unusualError{err}
}

type verified struct {
	attested *openface.Attested
	source   Source
	size     int64
}

// verify checks a manifest against the daemon's own witnesses, and that what
// it signs is safe to show and to install.
func (m *Manager) verify(manifest, torrentFile []byte) (*verified, error) {
	if len(manifest) > maxInput || len(torrentFile) > maxInput {
		return nil, errors.New("manifest or torrent file is too large")
	}
	man, err := openface.Parse(manifest)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	rules, err := m.opts.Rules()
	if err != nil {
		return nil, fmt.Errorf("trust list and policy: %w", err)
	}
	a, err := openface.Verify(man, rules.Witnesses, modelid.DefaultIgnore)
	if err != nil {
		return nil, err
	}
	// A witness signature says the files match a commit, not that the
	// strings are harmless in a terminal or an agent's context.
	for _, f := range []struct{ name, value string }{{"repo", a.RepoID}, {"revision", a.Revision}, {"license", a.License}} {
		if !plain(f.value) || (f.value == "" && f.name != "license") {
			return nil, fmt.Errorf("manifest %s is empty, too long or has unexpected characters", f.name)
		}
	}
	if err := store.CheckFormats(a.Files); err != nil {
		return nil, unrepeatable(a.Files, err)
	}
	v := &verified{attested: a}
	for _, f := range a.Files {
		v.size += f.Size
	}
	if err := rules.Check(a.ModelID, a.Tier, a.License, v.size); err != nil {
		return nil, err
	}
	v.source, err = source(man, torrentFile)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// plain reports whether s is short and made only of the characters used in
// repo names, revisions and license IDs.
func plain(s string) bool {
	if len(s) > 200 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_', c == '/', c == '+':
		default:
			return false
		}
	}
	return true
}

func newCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32: no bias
	var b [4]byte
	rand.Read(b[:])
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[:2]) + "-" + string(b[2:])
}
