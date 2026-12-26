package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// releaseConsole sends the messages of a fazai opened from the Finder or at login to a private log
// file: macOS would throw them away. Output that goes anywhere else stays, and so does --headless.
//
// Call it once the socket is held, so only the running daemon replaces the log.
func releaseConsole(opts daemonOptions) error {
	if opts.Headless || !discardsOutput(os.Stdout, os.Stderr) {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("log folder: %w", err)
	}
	l, err := openLogFile(filepath.Join(home, "Library", "Logs", "fazai"), daemonLogMax, [2]int{1, 2}, unix.Dup2)
	if err != nil {
		return err
	}
	log.SetOutput(l) // slog's default handler writes through it
	go l.watch(daemonLogLook)
	return nil
}
