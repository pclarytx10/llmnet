package daemonapi

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// peerIDs returns the uid and process of the other end of a Unix socket.
func peerIDs(fd int) (uid int, process string, err error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, "", err
	}
	// The process name is only a label, so failing to get it is fine.
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", cred.Pid)); err == nil {
		process = strings.TrimSpace(string(b))
	}
	return int(cred.Uid), process, nil
}
