//go:build unix

package tools

import "io/fs"

func platformOpenPath(string) error { return nil }

func platformRunExt(string) bool { return false }

func executable(fi fs.FileInfo) bool { return fi.Mode().Perm()&0o111 != 0 }
