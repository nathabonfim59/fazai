package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
)

// consoleFiles keeps the console's os.Files reachable after releaseConsole replaces them.
// FreeConsole may close their handles, and a later finalizer would then close whatever got the
// same handle value since.
var consoleFiles []*os.File

// releaseConsole closes the console window Windows opened just for this daemon, as it does for a
// console program started from Explorer, a browser or a shortcut: closing that window by hand
// would end fazai. Messages go to a private log file from then on. A console shared with a shell
// stays, and so do redirected output and --headless, whose output is the point.
//
// Call it once the socket is held, so only the running daemon replaces the log. On an error the
// console is still there.
func releaseConsole(opts daemonOptions) error {
	if opts.Headless || !ownsConsole() {
		return nil
	}
	root, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return fmt.Errorf("log folder: %w", err)
	}
	l, err := moveConsoleToLog(daemonLogMax, root, "fazai", "logs")
	if err != nil {
		return err
	}
	go l.watch(daemonLogLook)
	return nil
}

// ownsConsole tells whether this process is alone in its console and writes to it.
func ownsConsole() bool {
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		var mode uint32
		if windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) != nil {
			return false
		}
	}
	// The count is right even when the buffer is too small for every id; 0 is a failure.
	var ids [2]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}

// moveConsoleToLog points this process's output at a new log in root\elem…, of max bytes at
// most, and lets go of the console.
func moveConsoleToLog(max int64, root string, elem ...string) (*logFile, error) {
	f, err := createDaemonLog(root, elem...)
	if err != nil {
		return nil, err
	}
	// The process handles too: the Go runtime writes a crash to them, not to os.Stderr.
	h := windows.Handle(f.Fd())
	oldOut, oldErr := os.Stdout, os.Stderr
	restore := func() {
		_ = windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(oldOut.Fd()))
		_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(oldErr.Fd()))
	}
	if err := errors.Join(windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, h), windows.SetStdHandle(windows.STD_ERROR_HANDLE, h)); err != nil {
		restore()
		return nil, errors.Join(fmt.Errorf("redirect output: %w", err), f.Close())
	}
	if ok, _, err := procFreeConsole.Call(); ok == 0 {
		restore()
		return nil, errors.Join(fmt.Errorf("FreeConsole: %w", err), f.Close())
	}
	consoleFiles = append(consoleFiles, os.Stdin, oldOut, oldErr)
	os.Stdout, os.Stderr = f, f
	l := &logFile{max: max, next: emptyLog, f: f}
	log.SetOutput(l) // slog's default handler writes through it
	return l, nil
}

// createDaemonLog makes a new log in the private folder root\elem…, keeping the previous run's.
func createDaemonLog(root string, elem ...string) (*os.File, error) {
	dir, err := winsys.MkdirPrivate(root, elem...)
	if err != nil {
		return nil, fmt.Errorf("log folder: %w", err)
	}
	// Rename replaces the older log.
	if err := os.Rename(filepath.Join(dir, daemonLog), filepath.Join(dir, daemonOldLog)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("keep the previous log: %w", err)
	}
	f, err := winsys.CreatePrivateFile(dir, daemonLog)
	if err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	// That handle holds DELETE access, which locks out readers that don't share deletion (Notepad,
	// type). Reopened for writing only, the log can be read while fazai runs.
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	if f, err = os.OpenFile(filepath.Join(dir, daemonLog), os.O_WRONLY|os.O_APPEND, 0); err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	return f, nil
}

// emptyLog copies the log to the old one and empties it. It stays the same open file: nothing on
// Windows points os.Stdout and the process handles at another one while someone may be writing, and
// a program that shows the log would stop it from being renamed.
func emptyLog(f *os.File) (*os.File, error) {
	from, err := os.Open(f.Name())
	if err != nil {
		return nil, fmt.Errorf("keep the previous log: %w", err)
	}
	defer from.Close()
	old := filepath.Join(filepath.Dir(f.Name()), daemonOldLog)
	to, err := os.OpenFile(old, os.O_WRONLY|os.O_TRUNC, 0)
	if errors.Is(err, fs.ErrNotExist) {
		to, err = winsys.CreatePrivateFile(filepath.Dir(old), daemonOldLog)
	}
	if err != nil {
		return nil, fmt.Errorf("keep the previous log: %w", err)
	}
	_, err = io.Copy(to, from)
	if err = errors.Join(err, to.Close()); err != nil {
		return nil, fmt.Errorf("keep the previous log: %w", err)
	}
	// Through another handle: one that only appends may not cut the file.
	if err := os.Truncate(f.Name(), 0); err != nil {
		return nil, fmt.Errorf("empty the log: %w", err)
	}
	return f, nil
}
