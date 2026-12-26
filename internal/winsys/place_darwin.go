package winsys

import (
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// OpenedPath is where an open file is, by its handle.
func OpenedPath(f *os.File) (string, error) {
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

// PlaceID tells the folder at p from any other that could take its place, or is "" where the disk
// has no lasting numbers.
func PlaceID(p string) (string, error) {
	var fs unix.Statfs_t
	var st unix.Stat_t
	if err := unix.Statfs(p, &fs); err != nil {
		return "", &os.PathError{Op: "statfs", Path: p, Err: err}
	}
	if err := unix.Stat(p, &st); err != nil {
		return "", &os.PathError{Op: "stat", Path: p, Err: err}
	}
	return placeID(&fs, &st), nil
}

// OpenedID is PlaceID for an open folder.
func OpenedID(f *os.File) (string, error) {
	c, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var fs unix.Statfs_t
	var st unix.Stat_t
	var serr error
	if err := c.Control(func(fd uintptr) {
		if serr = unix.Fstatfs(int(fd), &fs); serr == nil {
			serr = unix.Fstat(int(fd), &st)
		}
	}); err != nil {
		return "", err
	}
	if serr != nil {
		return "", serr
	}
	return placeID(&fs, &st), nil
}

func placeID(fs *unix.Statfs_t, st *unix.Stat_t) string {
	if t := unix.ByteSliceToString(fs.Fstypename[:]); t != "apfs" && t != "hfs" {
		return "" // FAT and network disks may number files anew each time
	}
	// A number can be given again once its file is gone, but not with the same time.
	return fmt.Sprintf("%x-%x.%x", st.Ino, st.Btim.Sec, st.Btim.Nsec)
}
