//go:build unix

package winsys

import "path/filepath"

// Resolve gives the real path of something that exists.
func Resolve(p string) (string, error) { return filepath.EvalSymlinks(p) }

// OwnShare: only Windows opens a share of the network by its name.
func OwnShare(string) (bool, error) { return false, nil }
