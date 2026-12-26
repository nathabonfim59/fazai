//go:build unix

package tools

import (
	"io/fs"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

func realOpenPath(p string) (string, error) { return winsys.Resolve(p) }

func platformOpenPath(string) error { return nil }

func platformRunExt(string) bool { return false }

func executable(fi fs.FileInfo) bool { return fi.Mode().Perm()&0o111 != 0 }
