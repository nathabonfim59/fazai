package main

import (
	"errors"
	"os"
	"sync"
	"time"
)

// Where nothing else keeps a daemon's messages, on Windows and macOS, they go to a log file of its
// own. This is how big it gets; making a new one is each system's.

const (
	daemonLog    = "fazai.log"
	daemonOldLog = "fazai.old.log"

	// daemonLogMax is how big the log gets before it becomes the old one, so both stay under twice
	// that. A crash can go over it once.
	daemonLogMax = 5 << 20
	// daemonLogLook is how often its size is read, for what doesn't come through Write.
	daemonLogLook = time.Minute
)

// logFile is the daemon's log. Others write to its file too: the Go runtime a crash, a library its
// complaints.
type logFile struct {
	max int64
	// next keeps what f has as the old log and returns an empty one, which may be f again. After an
	// error f goes on as it was.
	next func(f *os.File) (*os.File, error)

	mu    sync.Mutex
	f     *os.File
	stuck bool // the last try to renew it failed; watch tries again, not every line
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
	if err != nil || l.stuck || st.Size() == 0 || st.Size()+more <= l.max {
		return err
	}
	f, err := l.next(l.f)
	if err != nil {
		l.stuck = true
		return err
	}
	l.f = f
	return nil
}

// look trims what others wrote, and tries again what failed.
func (l *logFile) look() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stuck = false
	return l.trim(0)
}

// watch keeps the size in bounds while others write to it. It never returns.
func (l *logFile) watch(every time.Duration) {
	for range time.Tick(every) {
		_ = l.look() // tried again at the next tick
	}
}
