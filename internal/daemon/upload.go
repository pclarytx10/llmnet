package daemon

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// A local job installs files the caller already has, such as a standard-mode
// store being moved to higher security. It is verified and approved like any
// other; only the bytes come from the caller instead of the network, into
// quarantine, and are hashed there before anything is installed.

var (
	ErrNotAwaiting = errors.New("job is not waiting for files")
	ErrNotYours    = errors.New("only the user who made the request can send its files")
	ErrBadUpload   = errors.New("not a file of this model, or longer than its signed size")
)

// Upload takes the files of an approved local job. next returns a piece of a
// file at a time, each file's pieces together and in order, then io.EOF. The
// install starts once every signed file has arrived at its signed size.
func (m *Manager) Upload(id string, c Caller, next func() (path string, data []byte, err error)) (Job, error) {
	m.mu.Lock()
	r, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return Job{}, ErrNotFound
	}
	err := m.awaiting(r)
	if err == nil && r.Submitter != c.UID {
		err = ErrNotYours
	}
	if err == nil && m.uploading[id] {
		err = ErrNotAwaiting
	}
	if err != nil {
		m.audit("upload_refused", r, c, err.Error())
		m.mu.Unlock()
		return r.Job, err
	}
	m.uploading[id] = true
	manifest, torrent := r.Manifest, r.Torrent
	m.audit("upload", r, c, "")
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.uploading, id)
		m.mu.Unlock()
	}()

	v, err := m.verify(manifest, torrent)
	if err != nil {
		return Job{}, err
	}
	if err := m.receive(id, v, next); err != nil {
		os.RemoveAll(m.quarantine(id))
		return Job{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.awaiting(r); err != nil {
		os.RemoveAll(m.quarantine(id))
		return r.Job, err
	}
	for _, f := range v.attested.Files {
		st, err := os.Stat(filepath.Join(m.quarantine(id), filepath.FromSlash(f.Path)))
		if err != nil || st.Size() != f.Size {
			return r.Job, nil // more to come, in another call
		}
	}
	m.start(id)
	return r.Job, nil
}

// awaiting is called with m.mu held.
func (m *Manager) awaiting(r *record) error {
	if !r.Local || r.State != StateDownloading || m.cancels[r.ID] != nil {
		return ErrNotAwaiting
	}
	return nil
}

func (m *Manager) receive(id string, v *verified, next func() (string, []byte, error)) error {
	sizes := map[string]int64{}
	for _, f := range v.attested.Files {
		sizes[f.Path] = f.Size
	}
	var out *os.File
	defer func() {
		if out != nil {
			out.Close()
		}
	}()
	var name string
	var written, done int64
	for {
		path, data, err := next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if out == nil || path != name {
			size, ok := sizes[path]
			if !ok || size < 0 {
				return ErrBadUpload
			}
			if out != nil {
				if err := out.Close(); err != nil {
					return err
				}
			}
			dst := filepath.Join(m.quarantine(id), filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return err
			}
			if out, err = os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err != nil {
				return err
			}
			name, written = path, 0
		}
		if written += int64(len(data)); written > sizes[name] {
			return ErrBadUpload
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
		done += int64(len(data))

		m.mu.Lock()
		r := m.jobs[id]
		cancelled := r.State == StateCancelled
		r.Done, r.Total = min(done, v.size), v.size
		m.mu.Unlock()
		if cancelled {
			return errCancelled
		}
	}
	if out == nil {
		return nil
	}
	err := out.Close()
	out = nil
	return err
}
