//go:build !windows

package plugin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// openNonblock keeps opening a FIFO from waiting for its other end.
const openNonblock = syscall.O_NONBLOCK

// tryLock takes an exclusive lock on f, which ends with the process.
func tryLock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return err == nil, err
}

func unlock(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_UN) }

// trustedDir reports whether programs may be taken from a folder with this info: only root and
// the user may put files there.
func trustedDir(_ string, info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && info.Mode().Perm()&0o002 == 0 && (st.Uid == 0 || int(st.Uid) == os.Getuid())
}

func executable(_ string, info fs.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// trustedProgram and behindAlias have work to do on Windows only.
func trustedProgram(string, []string) error { return nil }

func behindAlias(p string) (string, error) { return p, nil }

// systemPath is where programs are looked for when the environment has no PATH.
func systemPath() string { return "/usr/local/bin:/usr/bin:/bin" }

func resolve(p string) (string, error) { return filepath.EvalSymlinks(p) }

// loopback: only Windows opens a share of the network by its name.
func loopback(string) bool { return false }
