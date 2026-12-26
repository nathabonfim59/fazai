//go:build unix

package kit

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// A named pipe must not hold a worker up.
func TestReadHeaderOfAPipe(t *testing.T) {
	p := write(t, "x", nil) + ".pipe"
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(p)
	if _, err := ReadHeader(p); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a pipe: %v", err)
	}
}
