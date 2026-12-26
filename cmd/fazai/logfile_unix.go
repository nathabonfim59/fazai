//go:build unix

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	daemonLog    = "fazai.log"
	daemonOldLog = "fazai.old.log"

	// daemonLogMax is how big the log gets before it becomes the old one, so both stay under twice
	// that. A crash can go over it once.
	daemonLogMax = 5 << 20
	// daemonLogLook is how often its size is read, for what doesn't come through Write.
	daemonLogLook = time.Minute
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

// logFile is the daemon's log in a private folder. Standard output and error go to it as well, since
// the Go runtime writes a crash there and AppKit its complaints.
type logFile struct {
	dir string
	max int64
	std [2]int                     // the descriptors that follow the log
	dup func(from, onto int) error // dup2, which systems name differently

	mu sync.Mutex
	f  *os.File
}

// openLogFile starts a new log in dir, keeping the previous run's, and points std at it.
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
	l := &logFile{dir: dir, max: max, std: std, dup: dup}
	if err := l.next(); err != nil {
		return nil, err
	}
	return l, nil
}

// next makes the log the old one and starts another. After an error the log goes on as it was.
func (l *logFile) next() error {
	path := filepath.Join(l.dir, daemonLog)
	if err := os.Rename(path, filepath.Join(l.dir, daemonOldLog)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("keep the previous log: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("log file: %w", err)
	}
	for _, fd := range l.std {
		if err := l.dup(int(f.Fd()), fd); err != nil {
			return errors.Join(fmt.Errorf("redirect output: %w", err), f.Close())
		}
	}
	old := l.f
	l.f = f
	if old != nil {
		return old.Close()
	}
	return nil
}

// Write is for the log package. A log that can't be renewed goes on over its size rather than lose
// what is written.
func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.trim(int64(len(p)))
	n, werr := l.f.Write(p)
	return n, errors.Join(werr, err)
}

// trim starts a new log when more bytes would make this one too big.
func (l *logFile) trim(more int64) error {
	st, err := l.f.Stat()
	if err != nil || st.Size() == 0 || st.Size()+more <= l.max {
		return err
	}
	return l.next()
}

// watch keeps the size in bounds while others write to it. It never returns.
func (l *logFile) watch(every time.Duration) {
	for range time.Tick(every) {
		l.mu.Lock()
		_ = l.trim(0) // tried again at the next tick
		l.mu.Unlock()
	}
}
