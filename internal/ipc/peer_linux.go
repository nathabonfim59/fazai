package ipc

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/nathabonfim59/fazai/internal/ownproc"
)

const notRunningText = "fazai is not running (start it with `fazai` or `systemctl --user start fazai`)"

// defaultSocketPath is $XDG_RUNTIME_DIR/fazai/fazai.sock, or a per-uid directory under the temp
// dir when XDG_RUNTIME_DIR is unset.
func defaultSocketPath() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("fazai-%d", os.Getuid()))
	}
	return filepath.Join(dir, "fazai", "fazai.sock")
}

// maxUnixSocketPath is the longest socket path in bytes: sun_path holds 108 with its NUL.
const maxUnixSocketPath = 107

// samePeer serves only processes with the daemon's own uid, read with SO_PEERCRED.
func samePeer(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil || credErr != nil || cred == nil {
		return false
	}
	return int(cred.Uid) == os.Getuid()
}

// soPeerPIDFD is SO_PEERPIDFD (Linux 6.5): a handle on the process that connected, which its
// number, once used again, can't be mistaken for.
const soPeerPIDFD = 77

// callerOf names the process that connected. Call done when it was traced.
func callerOf(c *net.UnixConn) (ownproc.Caller, func()) {
	out := ownproc.Caller{Accepted: ownproc.Now()}
	raw, err := c.SyscallConn()
	if err != nil {
		return out, func() {}
	}
	pidfd := -1
	_ = raw.Control(func(fd uintptr) {
		if cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED); err == nil {
			out.PID = int(cred.Pid)
		}
		if p, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, soPeerPIDFD); err == nil {
			pidfd = p
		}
	})
	if pidfd < 0 {
		return out, func() {}
	}
	unix.CloseOnExec(pidfd)
	out.Same = func() bool { return !errors.Is(unix.PidfdSendSignal(pidfd, 0, nil, 0), unix.ESRCH) }
	return out, func() { _ = unix.Close(pidfd) }
}
