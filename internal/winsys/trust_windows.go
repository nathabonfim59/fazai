package winsys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// CheckWriters reports whether only the user and administrators can change path, a file or a
// folder. A link is judged itself and then where it leads. What can't be read is an error too.
func CheckWriters(path string) error {
	sid, err := CurrentUserSID()
	if err != nil {
		return err
	}
	user := sid.String()
	h, err := openAny(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, allShare)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := checkHandleWriters(h, path, user); err != nil {
		return err
	}
	tag, err := reparseTag(h)
	if err != nil {
		return fmt.Errorf("winsys: %s: %w", path, err)
	}
	if tag != windows.IO_REPARSE_TAG_SYMLINK && tag != windows.IO_REPARSE_TAG_MOUNT_POINT {
		return nil // not a link, or an app alias, which leads nowhere a file can be opened
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	to, err := windows.CreateFile(p, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, allShare, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer windows.CloseHandle(to)
	return checkHandleWriters(to, path, user)
}

func checkHandleWriters(h windows.Handle, path, user string) error {
	v, _, err := readSecurity(h)
	if err == nil {
		err = checkWriters(v, user)
	}
	if err != nil {
		return fmt.Errorf("winsys: %s %w", path, err)
	}
	return nil
}

// reparseTag is 0 for something that isn't a reparse point.
func reparseTag(h windows.Handle) (uint32, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return 0, fmt.Errorf("file information: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return 0, nil
	}
	b, err := reparseData(h)
	if err != nil {
		return 0, err
	}
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, nil
}

func reparseData(h windows.Handle) ([]byte, error) {
	b := make([]byte, windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE)
	var n uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &b[0], uint32(len(b)), &n, nil); err != nil {
		return nil, fmt.Errorf("read reparse point: %w", err)
	}
	if n < 8 {
		return nil, errors.New("read reparse point: cut short")
	}
	return b[:n], nil
}

// AppAlias returns the program behind an app execution alias, and "" for any other file.
func AppAlias(path string) (string, error) {
	h, err := openAny(path, windows.FILE_READ_ATTRIBUTES, allShare)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	if tag, err := reparseTag(h); err != nil || tag != tagAppExecLink {
		return "", err
	}
	b, err := reparseData(h)
	if err != nil {
		return "", err
	}
	return parseAppExecLink(b)
}

// PackagedApp reports a path in the folder where Windows keeps installed packages. Windows alone
// writes there, checks their signatures and starts them; an ordinary program often can't read it.
func PackagedApp(path string) bool {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil || root == "" {
		return false
	}
	dir := strings.ToLower(filepath.Join(root, "WindowsApps")) + `\`
	return strings.HasPrefix(strings.ToLower(filepath.Clean(path)), dir)
}
