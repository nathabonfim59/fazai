//go:build linux

// Package compositor finds out which Wayland compositor fazai runs in, and how to reach its windows.
package compositor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/niri"
	"github.com/nathabonfim59/fazai/internal/desktop/sway"
	"github.com/nathabonfim59/fazai/internal/wl/wire"
)

// ErrNoWindows is what every call answers under a compositor whose windows fazai can't reach.
var ErrNoWindows = errors.New("fazai can list and focus windows on niri and sway only; on this compositor use screenshots and the pointer")

// Session is the compositor of WAYLAND_DISPLAY.
type Session struct {
	Name    string // "niri", "sway" or "" for another one
	Windows desktop.Windows
}

// Find looks at the environment's sockets. A compositor started inside another one inherits the
// outer one's NIRI_SOCKET or SWAYSOCK, so a variable alone says little: the socket has to belong
// to the process that serves WAYLAND_DISPLAY. Only when that process can't be told do the
// variables decide.
func Find(getenv func(string) string) Session {
	pid := 0
	if display, err := wire.SocketPath(getenv); err == nil {
		pid = owner(display)
	}
	mine := func(socket string) bool {
		return socket != "" && (pid == 0 || owner(socket) == pid)
	}
	if s := getenv("NIRI_SOCKET"); mine(s) {
		return Session{"niri", &niri.Client{Socket: s}}
	}
	candidates := []string{getenv("SWAYSOCK")}
	if dir := getenv("XDG_RUNTIME_DIR"); dir != "" && pid != 0 {
		// The name sway gives its socket: a service may have WAYLAND_DISPLAY without SWAYSOCK, or
		// one left from the last session.
		candidates = append(candidates, filepath.Join(dir, fmt.Sprintf("sway-ipc.%d.%d.sock", unix.Getuid(), pid)))
	}
	for _, s := range candidates {
		if mine(s) {
			return Session{"sway", &sway.Client{Socket: s}}
		}
	}
	return Session{"", none{}}
}

// owner is the process that listens on a socket, or 0 when nobody does or it can't be told.
func owner(socket string) int {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return 0
	}
	defer conn.Close()
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	_ = raw.Control(func(fd uintptr) {
		if cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED); err == nil {
			pid = int(cred.Pid)
		}
	})
	if pid == 1 {
		return 0 // systemd made the socket for a compositor it starts
	}
	return pid
}

type none struct{}

func (none) List(context.Context) ([]desktop.Window, error) { return nil, ErrNoWindows }
func (none) Focused(context.Context) (desktop.Window, bool, error) {
	return desktop.Window{}, false, ErrNoWindows
}
func (none) Focus(context.Context, string) error           { return ErrNoWindows }
func (none) FocusedOutput(context.Context) (string, error) { return "", nil }
