package plugin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

const openNonblock = 0

// isJunction reports a folder that leads to another one. Go calls it neither a folder nor a link,
// only irregular, but Windows still marks it as a folder.
func isJunction(d fs.DirEntry) bool {
	if d.Type()&fs.ModeIrregular == 0 || d.IsDir() {
		return false
	}
	info, err := d.Info()
	if err != nil {
		return false
	}
	at, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && at.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
}

func tryLock(f *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return false, nil
	}
	return err == nil, err
}

func unlock(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{})
}

// trustedDir reports whether programs may be taken from this folder: only the user and
// administrators may put files there, by its ACL. One that can't be read isn't trusted.
func trustedDir(dir string, info fs.FileInfo) bool {
	return info.IsDir() && winsys.CheckWriters(dir) == nil
}

func executable(p string, info fs.FileInfo) bool {
	if info.Mode().IsRegular() {
		return true
	}
	alias, err := winsys.AppAlias(p)
	return err == nil && alias != ""
}

// behindAlias is the program an app execution alias starts, or p.
func behindAlias(p string) (string, error) {
	alias, err := winsys.AppAlias(p)
	if err != nil || alias == "" {
		return p, err
	}
	return filepath.Clean(alias), nil
}

// trustedProgram applies the rule of trustedDir to everything that starting p runs: the file, what
// a link or alias leads to, and for an npm .cmd file node and the script. The folder of each counts
// too, since Windows loads libraries from beside a program before any other place.
func trustedProgram(p string, env []string) error {
	files := []string{p}
	if strings.EqualFold(filepath.Ext(p), ".cmd") {
		if c, err := winsys.ResolveAgent(p, env); err == nil { // otherwise it won't start either
			files = append(append(files, c.Path), c.Args...)
		}
	}
	for _, f := range files {
		real, err := realProgram(f)
		if err != nil {
			return err
		}
		target, err := behindAlias(real)
		if err != nil {
			return err
		}
		look := []string{f, filepath.Dir(f), real, filepath.Dir(real)}
		if target != real && !winsys.PackagedApp(target) {
			look = append(look, target, filepath.Dir(target))
		}
		slices.Sort(look)
		for _, l := range slices.Compact(look) {
			if err := winsys.CheckWriters(l); err != nil {
				return err
			}
		}
	}
	return nil
}

func systemPath() string {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return ""
	}
	return sys
}
