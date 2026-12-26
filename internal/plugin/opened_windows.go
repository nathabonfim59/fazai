package plugin

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// openedPath is where an open file is, by its handle: no link, junction, drive made with subst or
// short name is left in it.
func openedPath(f *os.File) (string, error) {
	c, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var p string
	var perr error
	if err := c.Control(func(h uintptr) { p, perr = pathOf(windows.Handle(h)) }); err != nil {
		return "", err
	}
	return p, perr
}

func pathOf(h windows.Handle) (string, error) {
	for size := uint32(windows.MAX_PATH + 1); size <= 1<<16; {
		buf := make([]uint16, size)
		// FILE_NAME_NORMALIZED | VOLUME_NAME_DOS are both 0. n leaves out the terminator, unless buf
		// is too short: then it is the size to come back with.
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], size, 0)
		if err != nil {
			return "", err
		}
		if n < size {
			p := windows.UTF16ToString(buf[:n])
			if share, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
				return longName(`\\` + share), nil
			}
			if drive := strings.TrimPrefix(p, `\\?\`); len(drive) > 2 && drive[1] == ':' {
				return longName(drive), nil
			}
			return p, nil // a disk without a letter: checkName refuses it
		}
		size = n + 1
	}
	return "", errors.New("the path is too long")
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

func openPlace(p string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, err
	}
	// No access is asked for: that is enough to ask where it is. Backup semantics opens folders.
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: p, Err: err}
	}
	return h, nil
}

// resolve is filepath.EvalSymlinks, which leaves junctions as they are.
func resolve(p string) (string, error) {
	h, err := openPlace(p)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return pathOf(h)
}

// loopback reports a folder of the network that is on this computer, by whatever name.
func loopback(p string) bool {
	if !strings.HasPrefix(p, `\\`) {
		return false
	}
	h, err := openPlace(p)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var info [116]byte // FILE_REMOTE_PROTOCOL_INFO; Flags is at 16
	if windows.GetFileInformationByHandleEx(h, windows.FileRemoteProtocolInfo, &info[0], uint32(len(info))) != nil {
		return false
	}
	return binary.LittleEndian.Uint32(info[16:])&1 != 0 // REMOTE_PROTOCOL_INFO_FLAG_LOOPBACK
}
