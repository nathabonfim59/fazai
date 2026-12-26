package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

const consoleHelperEnv = "FAZAI_TEST_CONSOLE_DIR"

// TestConsoleHelper is the child of TestMoveConsoleToLog, alone in a hidden console of its own.
// Its exit code tells the parent how far it got.
func TestConsoleHelper(t *testing.T) {
	root := os.Getenv(consoleHelperEnv)
	if root == "" {
		t.Skip("helper process")
	}
	// go test children get no console handles of their own, so open the console's.
	con, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		os.Exit(10)
	}
	os.Stdout, os.Stderr = con, con
	if !ownsConsole() {
		os.Exit(11)
	}
	if _, err := moveConsoleToLog(200, root, "logs"); err != nil {
		os.Exit(12)
	}
	if ownsConsole() {
		os.Exit(13)
	}
	if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		f.Close()
		os.Exit(14) // still attached
	}
	slog.Warn("dropped", "text", strings.Repeat("x", 150))
	slog.Warn("old", "text", strings.Repeat("x", 150))
	slog.Warn("from slog")
	fmt.Fprintln(os.Stderr, "from stderr")
	go panic("from a crash") // not recovered by the testing package
	time.Sleep(10 * time.Second)
	os.Exit(15)
}

func TestMoveConsoleToLog(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestConsoleHelper$")
	cmd.Env = append(os.Environ(), consoleHelperEnv+"="+root)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
	err := cmd.Run()
	if code := cmd.ProcessState.ExitCode(); code != 2 { // 2 is a Go crash
		t.Fatalf("helper exited with %d (%v), want the crash's 2", code, err)
	}
	b, err := os.ReadFile(filepath.Join(root, "logs", daemonLog))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"from slog", "from stderr", "panic: from a crash"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("log lacks %q:\n%s", want, b)
		}
	}
	old, err := os.ReadFile(filepath.Join(root, "logs", daemonOldLog))
	if err != nil || !strings.Contains(string(old), "old") || strings.Contains(string(old)+string(b), "dropped") {
		t.Errorf("the old log is\n%s\n%v", old, err)
	}
	for _, name := range []string{daemonLog, daemonOldLog} {
		if err := winsys.VerifyPrivate(filepath.Join(root, "logs", name)); err != nil {
			t.Errorf("%s is not private: %v", name, err)
		}
	}
}

func TestOwnsConsoleNeedsConsoleOutput(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old }()
	if ownsConsole() {
		t.Fatal("redirected output counted as a console")
	}
}

func TestCreateDaemonLogKeepsPreviousRun(t *testing.T) {
	root := t.TempDir()
	for _, run := range []string{"one", "two", "three"} {
		f, err := createDaemonLog(root, "logs")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(run); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, "logs")
	for name, want := range map[string]string{daemonLog: "three", daemonOldLog: "two"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", name, b, err, want)
		}
		if err := winsys.VerifyPrivate(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is not private: %v", name, err)
		}
	}
}

// Most Windows programs open a file for reading without sharing deletion.
func TestDaemonLogReadableWhileOpen(t *testing.T) {
	root := t.TempDir()
	f, err := createDaemonLog(root, "logs")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	name, err := windows.UTF16PtrFromString(filepath.Join(root, "logs", daemonLog))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("the log can't be read while fazai runs: %v", err)
	}
	windows.CloseHandle(h)
}

// A log someone is reading is renewed all the same, and whoever has its file open writes on in it.
func TestDaemonLogStaysInBounds(t *testing.T) {
	root := t.TempDir()
	f, err := createDaemonLog(root, "logs")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	name, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	l := &logFile{max: 1000, next: emptyLog, f: f}
	for i := range 200 {
		if _, err := fmt.Fprintf(l, "%090d\n", i); err != nil {
			t.Fatal(err)
		}
		if st, err := f.Stat(); err != nil || st.Size() > 1000 {
			t.Fatalf("%d bytes after line %d, %v", st.Size(), i, err)
		}
	}
	if _, err := f.WriteString(strings.Repeat("y", 1500)); err != nil {
		t.Fatal(err)
	}
	if err := l.look(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("new"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.Name())
	old, oerr := os.ReadFile(filepath.Join(root, "logs", daemonOldLog))
	if err != nil || oerr != nil || string(b) != "new" || !strings.HasSuffix(string(old), "yyy") {
		t.Errorf("the log is %q, %v; the old one ends wrong or %v", b, err, oerr)
	}
}
