package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPTY returns both ends of a new pseudo-terminal.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Skip(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Skip(err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { slave.Close() })
	return master, slave
}

func TestHiddenPrompt(t *testing.T) {
	master, slave := openPTY(t)
	if !isTerminal(slave) {
		t.Fatal("a pty isn't a terminal")
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		fmt.Fprint(master, "hunter2\n")
	}()
	got, err := readHidden(slave)
	if err != nil || strings.TrimSpace(got) != "hunter2" {
		t.Fatalf("%q %v", got, err)
	}
	old, err := unix.IoctlGetTermios(int(slave.Fd()), termiosGet)
	if err != nil || old.Lflag&unix.ECHO == 0 {
		t.Error("the terminal still hides what is typed")
	}
	fmt.Fprint(slave, "END")
	buf := make([]byte, 256)
	n, _ := master.Read(buf)
	if strings.Contains(string(buf[:n]), "hunter2") {
		t.Errorf("the value was shown: %q", buf[:n])
	}
}
