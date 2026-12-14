//go:build !darwin || !cgo

package authz

// Supported reports whether this build can show the macOS dialog.
const Supported = false

// New fails: there is no dialog to ask with.
func New() (form []byte, free func(), err error) { return nil, nil, ErrUnsupported }

// Ask fails, which refuses the approval.
func Ask(form []byte, prompt string) error { return ErrUnsupported }

// CheckRight fails: there is no authorization database.
func CheckRight() error { return ErrUnsupported }
