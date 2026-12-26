package plugin

import (
	"os"
	"strconv"
)

// openedPath is where an open file is, by its handle.
func openedPath(f *os.File) (string, error) {
	c, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var p string
	var lerr error
	// Without f.Fd, which would have reads wait on a pipe.
	if err := c.Control(func(fd uintptr) { p, lerr = os.Readlink("/proc/self/fd/" + strconv.Itoa(int(fd))) }); err != nil {
		return "", err
	}
	return p, lerr
}
