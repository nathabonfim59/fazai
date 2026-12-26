package plugin

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openedPath is where an open file is, by its handle.
func openedPath(f *os.File) (string, error) {
	c, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	buf := make([]byte, 4*unix.PathMax) // MAXPATHLEN is what the system writes at most
	var cerr error
	// ABI: fcntl(int, F_GETPATH, char[MAXPATHLEN]); buf is Go memory kept alive for the call.
	if err := c.Control(func(fd uintptr) {
		_, cerr = unix.FcntlInt(fd, unix.F_GETPATH, int(uintptr(unsafe.Pointer(&buf[0]))))
	}); err != nil {
		return "", err
	}
	runtime.KeepAlive(buf)
	return unix.ByteSliceToString(buf), cerr
}
