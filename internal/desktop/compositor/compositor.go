//go:build linux

// Package compositor finds out which Wayland compositor fazai runs in, and how to reach its windows.
package compositor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/hyprland"
	"github.com/nathabonfim59/fazai/internal/desktop/niri"
	"github.com/nathabonfim59/fazai/internal/desktop/sway"
	"github.com/nathabonfim59/fazai/internal/wl/wire"
)

// ErrNoWindows is what every call answers under a compositor whose windows fazai can't reach.
var ErrNoWindows = errors.New("fazai can list and focus windows on niri, sway and Hyprland only; on this compositor use screenshots and the pointer")

// Session is the compositor of WAYLAND_DISPLAY.
type Session struct {
	Name    string // "niri", "sway", "hyprland" or "" for another one
	Windows desktop.Windows
}

// Find looks at the environment's sockets. A compositor started inside another one inherits the
// outer one's NIRI_SOCKET, SWAYSOCK or HYPRLAND_INSTANCE_SIGNATURE, so a variable alone says
// little: the socket has to belong to the process that serves WAYLAND_DISPLAY. Only when that
// process can't be told does the variable decide, and only if there is no second one.
func Find(getenv func(string) string) Session {
	dir := getenv("XDG_RUNTIME_DIR")
	niriSocket, swaySocket := getenv("NIRI_SOCKET"), getenv("SWAYSOCK")
	hyprSocket := hyprland.SocketPath(dir, getenv("HYPRLAND_INSTANCE_SIGNATURE"))

	pid := 0
	if display, err := wire.SocketPath(getenv); err == nil {
		pid = owner(display)
	}
	if pid == 0 {
		if hyprSocket != "" && owner(hyprSocket) == 0 {
			hyprSocket = "" // the signature of a session that is over
		}
		switch {
		case niriSocket != "" && swaySocket == "" && hyprSocket == "":
			return Session{"niri", &niri.Client{Socket: niriSocket}}
		case swaySocket != "" && niriSocket == "" && hyprSocket == "":
			return Session{"sway", &sway.Client{Socket: swaySocket}}
		case hyprSocket != "" && niriSocket == "" && swaySocket == "":
			return Session{"hyprland", &hyprland.Client{Socket: hyprSocket}}
		}
		return Session{"", none{}}
	}

	mine := func(sockets ...string) string {
		for _, s := range sockets {
			if s != "" && owner(s) == pid {
				return s
			}
		}
		return ""
	}
	if s := mine(niriSocket); s != "" {
		return Session{"niri", &niri.Client{Socket: s}}
	}
	// A service may have WAYLAND_DISPLAY without the compositor's own variable, or one left from the
	// last session. Both sway and Hyprland put their sockets where they can be found without it.
	sways, hyprs := []string{swaySocket}, []string{hyprSocket}
	if dir != "" {
		sways = append(sways, filepath.Join(dir, fmt.Sprintf("sway-ipc.%d.%d.sock", unix.Getuid(), pid)))
		if instances, err := os.ReadDir(filepath.Join(dir, "hypr")); err == nil {
			for _, i := range instances {
				hyprs = append(hyprs, hyprland.SocketPath(dir, i.Name()))
			}
		}
	}
	if s := mine(sways...); s != "" {
		return Session{"sway", &sway.Client{Socket: s}}
	}
	if s := mine(hyprs...); s != "" {
		return Session{"hyprland", &hyprland.Client{Socket: s}}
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
