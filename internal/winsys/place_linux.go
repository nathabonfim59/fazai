package winsys

import (
	"fmt"
	"os"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

// OpenedPath is where an open file is, by its handle.
func OpenedPath(f *os.File) (string, error) {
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

// lastingDisks number their files for good. Others, such as FAT, FUSE and network disks, may number
// them anew each time they are mounted.
var lastingDisks = []uint32{unix.EXT4_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.F2FS_SUPER_MAGIC,
	unix.BCACHEFS_SUPER_MAGIC, unix.TMPFS_MAGIC, 0x2fc12fc1 /* ZFS */}

// PlaceID tells the folder at p from any other that could take its place, or is "" where the disk
// has no lasting numbers.
func PlaceID(p string) (string, error) {
	var fs unix.Statfs_t
	if err := unix.Statfs(p, &fs); err != nil {
		return "", &os.PathError{Op: "statfs", Path: p, Err: err}
	}
	return placeID(&fs, unix.AT_FDCWD, p, 0)
}

// OpenedID is PlaceID for an open folder.
func OpenedID(f *os.File) (id string, err error) {
	c, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var ierr error
	if err := c.Control(func(fd uintptr) {
		var fs unix.Statfs_t
		if ierr = unix.Fstatfs(int(fd), &fs); ierr == nil {
			id, ierr = placeID(&fs, int(fd), "", unix.AT_EMPTY_PATH)
		}
	}); err != nil {
		return "", err
	}
	return id, ierr
}

func placeID(fs *unix.Statfs_t, dir int, p string, flags int) (string, error) {
	if !slices.Contains(lastingDisks, uint32(fs.Type)) {
		return "", nil
	}
	var st unix.Statx_t
	if err := unix.Statx(dir, p, flags, unix.STATX_INO|unix.STATX_BTIME, &st); err != nil {
		return "", &os.PathError{Op: "statx", Path: p, Err: err}
	}
	// A number is given again once its file is gone, but not with the same time. The device isn't
	// part of it: that changes with the order disks are found in.
	id := fmt.Sprintf("%x", st.Ino)
	if st.Mask&unix.STATX_BTIME != 0 {
		id += fmt.Sprintf("-%x.%x", st.Btime.Sec, st.Btime.Nsec)
	}
	return id, nil
}
