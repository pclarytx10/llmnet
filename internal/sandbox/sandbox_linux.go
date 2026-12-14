//go:build amd64 || arm64

package sandbox

import (
	"context"
	"os/exec"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func command(ctx context.Context, exe, ext string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, exe, Arg, ext), nil
}

// denied are the system calls that reach the network, the filesystem or
// other processes. Each fails with EPERM.
var denied = append([]uint32{
	unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_CONNECT, unix.SYS_BIND, unix.SYS_LISTEN,
	unix.SYS_ACCEPT, unix.SYS_ACCEPT4, unix.SYS_SENDTO, unix.SYS_SENDMSG,
	unix.SYS_OPENAT, unix.SYS_OPENAT2, unix.SYS_UNLINKAT, unix.SYS_MKDIRAT, unix.SYS_RENAMEAT2,
	unix.SYS_LINKAT, unix.SYS_SYMLINKAT, unix.SYS_FCHMODAT, unix.SYS_FCHOWNAT, unix.SYS_TRUNCATE,
	unix.SYS_EXECVE, unix.SYS_EXECVEAT, unix.SYS_PTRACE, unix.SYS_KILL,
	unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PIDFD_OPEN,
	unix.SYS_IO_URING_SETUP, unix.SYS_MOUNT, unix.SYS_UNSHARE, unix.SYS_SETNS, unix.SYS_BPF,
}, deniedArch...)

// confine installs a seccomp filter on every thread of this process.
func confine() error {
	const (
		ld, jeq, jge, ret = 0x20, 0x15, 0x35, 0x06
		allow             = 0x7fff0000
		deny              = 0x00050000 | uint32(unix.EPERM) // SECCOMP_RET_ERRNO
		kill              = 0x80000000                      // SECCOMP_RET_KILL_PROCESS
		offNr, offArch    = 0, 4
	)
	filter := []unix.SockFilter{
		{Code: ld, K: offArch},
		{Code: jeq, Jt: 1, K: auditArch},
		{Code: ret, K: kill},
		{Code: ld, K: offNr},
		// Numbers from here up are the x32 ABI on amd64, and unused on arm64.
		{Code: jge, Jf: 1, K: 0x40000000},
		{Code: ret, K: kill},
	}
	for _, nr := range denied {
		filter = append(filter, unix.SockFilter{Code: jeq, Jf: 1, K: nr}, unix.SockFilter{Code: ret, K: deny})
	}
	filter = append(filter, unix.SockFilter{Code: ret, K: allow})
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}

	// no_new_privs is per thread until TSYNC copies it with the filter.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	const setModeFilter, tsync = 1, 1
	r, _, errno := unix.Syscall(unix.SYS_SECCOMP, setModeFilter, tsync, uintptr(unsafe.Pointer(&prog)))
	if errno != 0 {
		return errno
	}
	if r != 0 {
		return unix.EBUSY // a thread could not be synchronised
	}
	return nil
}
