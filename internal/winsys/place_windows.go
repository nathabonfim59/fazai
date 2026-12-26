package winsys

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenedPath is where an open file is, by its handle: no link, junction, drive made with subst or
// short name is left in it.
func OpenedPath(f *os.File) (p string, err error) {
	err = withHandle(f, func(h windows.Handle) error { p, err = pathOf(h); return err })
	return p, err
}

func withHandle(f *os.File, do func(windows.Handle) error) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var derr error
	if err := c.Control(func(h uintptr) { derr = do(windows.Handle(h)) }); err != nil {
		return err
	}
	return derr
}

// pathOf is finalPath as people write it.
func pathOf(h windows.Handle) (string, error) {
	p, err := finalPath(h)
	if err != nil {
		return "", err
	}
	if share, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		return longName(`\\` + share), nil
	}
	if drive := strings.TrimPrefix(p, `\\?\`); len(drive) > 2 && drive[1] == ':' {
		return longName(drive), nil
	}
	return p, nil // a disk without a letter: NotPlain
}

// longName writes out short names (PROGRA~1). Windows mostly has by now, but not on every server,
// and Wine leaves them. It follows no links.
func longName(p string) string {
	if !strings.Contains(p, "~") {
		return p
	}
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}

// openPlace opens what p leads to without asking for any access: enough to ask about it, and
// possible where reading isn't allowed.
func openPlace(p string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateFile(name, 0, allShare, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0) // folders too
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: p, Err: err}
	}
	return h, nil
}

// Resolve gives the real path of something that exists. filepath.EvalSymlinks leaves junctions as
// they are, and drives made with subst.
func Resolve(p string) (string, error) {
	h, err := openPlace(p)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return pathOf(h)
}

// PlaceID tells the folder at p from any other that could take its place, or is "" where the disk
// has no lasting numbers.
func PlaceID(p string) (string, error) {
	h, err := openPlace(p)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return placeID(h)
}

// OpenedID is PlaceID for an open folder.
func OpenedID(f *os.File) (id string, err error) {
	err = withHandle(f, func(h windows.Handle) error { id, err = placeID(h); return err })
	return id, err
}

func placeID(h windows.Handle) (string, error) {
	fs, _, err := volumeOf(h)
	if err != nil {
		return "", err
	}
	if fs != "NTFS" && fs != "ReFS" {
		return "", nil // FAT numbers files by where they are listed
	}
	// ABI: FILE_ID_INFO, a ULONGLONG with the volume's serial number and 16 bytes of file id. The
	// words give the buffer its alignment.
	var info [3]uint64
	if err := windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return "", fmt.Errorf("file id: %w", err)
	}
	return fmt.Sprintf("%x-%x.%x", info[0], info[1], info[2]), nil
}

func volumeOf(h windows.Handle) (fs string, serial uint32, err error) {
	var name [windows.MAX_PATH + 1]uint16
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, &serial, nil, nil, &name[0], uint32(len(name))); err != nil {
		return "", 0, fmt.Errorf("volume information: %w", err)
	}
	return windows.UTF16ToString(name[:]), serial, nil
}

// OwnShare reports whether p, a real path, is a share of the network that is on this computer, by
// whatever name. An error means that it can't be told.
func OwnShare(p string) (bool, error) {
	if !strings.HasPrefix(p, `\\`) {
		return false, nil
	}
	h, err := openPlace(p)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var info [116]byte // FILE_REMOTE_PROTOCOL_INFO; Flags is at 16
	if err := windows.GetFileInformationByHandleEx(h, windows.FileRemoteProtocolInfo, &info[0], uint32(len(info))); err != nil {
		return false, fmt.Errorf("remote protocol: %w", err)
	}
	if binary.LittleEndian.Uint32(info[16:])&1 != 0 { // REMOTE_PROTOCOL_INFO_FLAG_LOOPBACK
		return true, nil
	}
	// A server passes on the serial number of the disk a share is on.
	_, serial, err := volumeOf(h)
	if err != nil {
		return false, err
	}
	ours, err := localSerials()
	return ours[serial], err
}

// localSerials are the numbers of this computer's disks, with a letter or without.
func localSerials() (map[uint32]bool, error) {
	var name [windows.MAX_PATH + 1]uint16
	find, err := windows.FindFirstVolume(&name[0], uint32(len(name)))
	if err != nil {
		return nil, fmt.Errorf("list the disks: %w", err)
	}
	defer windows.FindVolumeClose(find)
	all := map[uint32]bool{}
	for {
		var serial uint32
		if windows.GetVolumeInformation(&name[0], nil, 0, &serial, nil, nil, nil, 0) == nil { // not an empty drive
			all[serial] = true
		}
		err := windows.FindNextVolume(find, &name[0], uint32(len(name)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return all, nil
		}
		if err != nil {
			return nil, fmt.Errorf("list the disks: %w", err)
		}
	}
}
