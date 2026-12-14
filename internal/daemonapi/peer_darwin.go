package daemonapi

import "golang.org/x/sys/unix"

// peerIDs returns the uid and process of the other end of a Unix socket.
func peerIDs(fd int) (uid int, process string, err error) {
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, "", err
	}
	// The process name is only a label, so failing to get it is fine.
	if pid, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID); err == nil {
		process = ProcessName(pid)
	}
	return int(cred.Uid), process, nil
}

// ProcessName is the short name of a running process, or "".
func ProcessName(pid int) string {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return ""
	}
	return unix.ByteSliceToString(p.Proc.P_comm[:])
}
