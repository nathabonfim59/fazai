package tools

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

var procAssocIsDangerous = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocIsDangerous")

// realOpenPath is where p really is, so that the user reads that and not the name of a junction. A
// drive letter given to a share stays: links on it are followed, and Windows makes no junction to a
// share.
func realOpenPath(p string) (string, error) {
	real, err := winsys.Resolve(p)
	if err == nil && strings.HasPrefix(real, `\\`) {
		return filepath.EvalSymlinks(p)
	}
	return real, err
}

// platformOpenPath accepts a path on a local or mapped drive that names exactly one file: no share,
// device, stream or name Windows would rewrite.
func platformOpenPath(p string) error {
	drive := len(p) == 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
	if !drive && !winLocalAbs(strings.TrimRight(p, `\/`)) {
		return openFileErr("%q is not a plain path on a drive", p)
	}
	return nil
}

// platformRunExt also asks Windows, which knows the types it warns about when they are downloaded.
// Without a type the shell may start a program of that name with .exe added, so that is refused too.
func platformRunExt(ext string) bool {
	if ext == "" || ext == "." {
		return true
	}
	p, err := windows.UTF16PtrFromString(ext)
	if err != nil || procAssocIsDangerous.Find() != nil {
		return true
	}
	bad, _, _ := procAssocIsDangerous.Call(uintptr(unsafe.Pointer(p)))
	return bad != 0
}

// executable is always false: Windows goes by the file type, not by a mode.
func executable(fs.FileInfo) bool { return false }

func (r *Registry) openTarget(ctx context.Context, t openTarget) (string, error) {
	p := t.path
	if t.dir && !strings.HasSuffix(p, `\`) {
		p += `\` // or the shell could prefer "name.exe" next to the folder "name"
	}
	if err := r.shellOpenTarget(ctx, "open_file", p, t.path, "; check that an app is set for this kind of file"); err != nil {
		return "", err
	}
	return "Opened " + t.path + " in its default app.", nil
}
