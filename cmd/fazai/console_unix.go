//go:build !windows && !darwin

package main

// releaseConsole does nothing: Windows opens a console window for a program started from the desktop,
// macOS throws its output away, and here systemd keeps it.
func releaseConsole(daemonOptions) error { return nil }
