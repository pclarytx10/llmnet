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
	return int(cred.Uid), ProcessName(int(cred.Pid)), nil
}

// ProcessName is the short name of a running process, or "".
func ProcessName(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
