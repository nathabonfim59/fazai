//go:build unix

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// discardsOutput reports whether everything this process prints goes to /dev/null, as macOS has it
// for an app opened from the Finder or at login. A terminal or a file is someone's choice.
func discardsOutput(out ...*os.File) bool {
	null, err := os.Stat(os.DevNull)
	if err != nil {
		return false
	}
	for _, f := range out {
		if st, err := f.Stat(); err != nil || !os.SameFile(st, null) {
			return false
		}
	}
	return true
}

// openLogFile starts a new log in dir, a private folder, keeping the previous run's. The descriptors
// std follow it, since the Go runtime writes a crash there and AppKit its complaints. dup is dup2,
// which systems name differently.
func openLogFile(dir string, max int64, std [2]int, dup func(from, onto int) error) (*logFile, error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, fmt.Errorf("log folder: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("log folder: %w", err)
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("log folder: %w", err)
	}
	if own, ok := st.Sys().(*syscall.Stat_t); !st.IsDir() || !ok || int(own.Uid) != os.Getuid() || st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("log folder: %s isn't a folder only you can open", dir)
	}
	next := func(old *os.File) (*os.File, error) { return nextLog(dir, old, std, dup) }
	f, err := next(nil)
	if err != nil {
		return nil, err
	}
	return &logFile{max: max, next: next, f: f}, nil
}

// nextLog makes the log the old one, starts another that std follows, and closes old, if there is one.
func nextLog(dir string, old *os.File, std [2]int, dup func(from, onto int) error) (*os.File, error) {
	path := filepath.Join(dir, daemonLog)
	if err := os.Rename(path, filepath.Join(dir, daemonOldLog)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("keep the previous log: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	for _, fd := range std {
		if err := dup(int(f.Fd()), fd); err != nil {
			return nil, errors.Join(fmt.Errorf("redirect output: %w", err), f.Close())
		}
	}
	if old != nil {
		_ = old.Close() // everything in it was written
	}
	return f, nil
}
