package main

import (
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// logfile_unix.go is macOS's, but nothing in it is: only the call to dup2 differs.

func dupLinux(from, onto int) error { return unix.Dup3(from, onto, 0) }

const logHelperEnv = "FAZAI_TEST_LOG_DIR"

// TestLogHelper is the child of TestLogTakesEverything, with /dev/null for output.
func TestLogHelper(t *testing.T) {
	dir := os.Getenv(logHelperEnv)
	if dir == "" {
		t.Skip("helper process")
	}
	if !discardsOutput(os.Stdout, os.Stderr) {
		os.Exit(11)
	}
	l, err := openLogFile(dir, 200, [2]int{1, 2}, dupLinux)
	if err != nil || discardsOutput(os.Stderr) {
		os.Exit(12)
	}
	log.SetOutput(l)
	slog.Warn("dropped", "text", strings.Repeat("x", 150))
	slog.Warn("old", "text", strings.Repeat("x", 150))
	slog.Warn("from slog")
	fmt.Println("from stdout")
	go panic("from a crash") // not recovered by the testing package
	time.Sleep(10 * time.Second)
	os.Exit(15)
}

func TestLogTakesEverything(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Logs", "fazai")
	c := exec.Command(os.Args[0], "-test.run=^TestLogHelper$")
	c.Env = append(os.Environ(), logHelperEnv+"="+dir)
	if err := c.Run(); c.ProcessState.ExitCode() != 2 { // a Go crash
		t.Fatalf("the helper exited with %d: %v", c.ProcessState.ExitCode(), err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, %v", name, st.Mode(), err)
		}
		return string(b)
	}
	got, old := read(daemonLog), read(daemonOldLog)
	for _, want := range []string{"from slog", "from stdout", "panic: from a crash"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(old, "old") || strings.Contains(old+got, "dropped") {
		t.Errorf("the old log is\n%s", old)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the folder has mode %v, %v", st.Mode(), err)
	}
}

func TestLogFolderMustBePrivate(t *testing.T) {
	open := filepath.Join(t.TempDir(), "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{open, link} {
		if _, err := openLogFile(dir, 100, [2]int{}, func(int, int) error { t.Error("redirected"); return nil }); err == nil {
			t.Errorf("%s was used", dir)
		}
	}
}

func TestLogStaysInBounds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "log")
	l, err := openLogFile(dir, 1000, [2]int{}, func(int, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		if _, err := fmt.Fprintf(l, "%090d\n", i); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if st, err := f.Info(); err != nil || st.Size() > 1000 {
			t.Errorf("%s: %d bytes, %v", f.Name(), st.Size(), err)
		}
	}
	if len(files) != 2 {
		t.Errorf("files %v", files)
	}
	// Written past the log package, as a library does.
	if _, err := l.f.WriteString(strings.Repeat("y", 1500)); err != nil {
		t.Fatal(err)
	}
	if err := l.look(); err != nil {
		t.Fatal(err)
	}
	if st, err := l.f.Stat(); err != nil || st.Size() != 0 {
		t.Errorf("after a look: %d bytes, %v", st.Size(), err)
	}
}

func TestATerminalKeepsItsOutput(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !discardsOutput(null, null) || discardsOutput(null, f) || discardsOutput(f, null) {
		t.Error("a file is taken for /dev/null, or the other way round")
	}
}
