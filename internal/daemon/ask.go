package daemon

import (
	"context"
	"os"
	"sort"
	"time"
)

// Answer is what a person said when asked about a waiting job.
type Answer int

const (
	AnswerLater Answer = iota // no answer: the job stays waiting
	AnswerApprove
	AnswerDeny
)

// startAsking runs Options.Ask for each waiting job, one at a time, so that
// requests can't stack windows. A job is asked about once per run of the
// daemon: asking to install it again doesn't bring the question back.
func (m *Manager) startAsking() {
	if m.opts.Ask == nil {
		return
	}
	var waiting []*record
	for _, r := range m.jobs {
		if r.State == StatePending {
			waiting = append(waiting, r)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].Created.Before(waiting[j].Created) })
	for _, r := range waiting {
		m.queue(r.ID)
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		for {
			select {
			case <-m.ctx.Done():
				return
			case id := <-m.asks:
				m.ask(id)
			}
		}
	}()
}

// queue lines a job up to be asked about. If the line is full the job can
// still be approved from the command line.
func (m *Manager) queue(id string) {
	if m.opts.Ask == nil {
		return
	}
	select {
	case m.asks <- id:
	default:
	}
}

// ask puts one job to the person and acts on the answer.
func (m *Manager) ask(id string) {
	j, err := m.Get(id)
	if err != nil || j.State != StatePending {
		return
	}
	// The question goes away if the job is settled some other way first.
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if now, err := m.Get(id); err != nil || now.State != StatePending {
					cancel()
					return
				}
			}
		}
	}()

	answer, err := m.opts.Ask(ctx, j)
	if ctx.Err() != nil {
		return
	}
	c := Caller{UID: os.Getuid(), Process: "llmnetd", Client: "window"}
	switch {
	case err != nil:
		m.mu.Lock()
		defer m.mu.Unlock()
		m.audit("ask_failed", m.jobs[id], c, err.Error())
	case answer == AnswerApprove:
		m.Approve(id, j.ModelID, c) // a refusal is in the audit log
	case answer == AnswerDeny:
		m.Deny(id, c)
	}
}
