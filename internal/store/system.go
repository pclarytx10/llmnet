package store

import "os"

// Higher-security mode (design decision D1): a separate llmnet user owns the
// store, trust list and policy, so they are at fixed paths that only root
// and that user can change.
const (
	SystemRoot   = "/var/lib/llmnet"
	SystemConfig = "/etc/llmnet"
	// SystemMarker is made by the setup script, as root.
	SystemMarker = SystemConfig + "/system"
)

// SystemInstalled reports whether this machine is set up in higher-security
// mode.
var SystemInstalled = func() bool {
	_, err := os.Stat(SystemMarker)
	return err == nil
}
