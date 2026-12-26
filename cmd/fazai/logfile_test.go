package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A log that can't be renewed keeps every line, and isn't copied or renamed again for each of them.
func TestLogThatCannotBeRenewedGoesOn(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), daemonLog))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tries, broken := 0, errors.New("no space")
	l := &logFile{max: 10, f: f, next: func(f *os.File) (*os.File, error) {
		tries++
		if broken != nil {
			return nil, broken
		}
		return f, f.Truncate(0)
	}}
	for range 5 {
		_, _ = l.Write([]byte("12345678"))
	}
	if st, err := f.Stat(); err != nil || st.Size() != 40 || tries != 1 {
		t.Errorf("%d bytes after %d tries, %v; want 40 after 1", st.Size(), tries, err)
	}
	if err := l.look(); !errors.Is(err, broken) || tries != 2 {
		t.Errorf("a look says %v after %d tries", err, tries)
	}
	broken = nil
	if err := l.look(); err != nil || tries != 3 {
		t.Errorf("a look says %v after %d tries", err, tries)
	}
	if st, err := f.Stat(); err != nil || st.Size() != 0 {
		t.Errorf("%d bytes, %v", st.Size(), err)
	}
}
