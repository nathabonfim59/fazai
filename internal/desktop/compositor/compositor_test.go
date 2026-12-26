//go:build linux

package compositor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nathabonfim59/fazai/internal/desktop/hyprland"
	"github.com/nathabonfim59/fazai/internal/desktop/niri"
	"github.com/nathabonfim59/fazai/internal/desktop/sway"
)

// A compositor is a process with sockets, so another one needs another process: this binary again.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "listen" {
		for _, p := range os.Args[2:] {
			if _, err := net.Listen("unix", p); err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
		}
		fmt.Println("ready")
		bufio.NewReader(os.Stdin).ReadByte() // until the test ends
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// listen starts a process that listens on the sockets, and returns its pid.
func listen(t *testing.T, paths ...string) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"listen"}, paths...)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		t.Fatalf("listener: %q", line)
	}
	return cmd.Process.Pid
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	listen(t, at("wl-niri"), at("niri.sock"))
	listen(t, at("wl-sway"), at("sway.sock"))
	pid := listen(t, at("wl-sway2"), at("sway2.sock"))
	listen(t, at("wl-other"))
	for _, sig := range []string{"one", "two", "over"} {
		if err := os.MkdirAll(at("hypr/"+sig), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	listen(t, at("wl-hypr"), at("hypr/one/.socket.sock"))
	listen(t, at("wl-hypr2"), at("hypr/two/.socket.sock"))
	// The name by which a sway is found that no variable tells of.
	if err := os.Symlink(at("sway2.sock"), at(fmt.Sprintf("sway-ipc.%d.%d.sock", os.Getuid(), pid))); err != nil {
		t.Fatal(err)
	}
	const hypr1, hypr2 = "hypr/one/.socket.sock", "hypr/two/.socket.sock"
	for _, tt := range []struct {
		name, display, niri, sway, hypr string
		want, socket                    string
	}{
		{"niri", "wl-niri", "niri.sock", "", "", "niri", "niri.sock"},
		{"sway", "wl-sway", "", "sway.sock", "", "sway", "sway.sock"},
		{"Hyprland", "wl-hypr", "", "", "one", "hyprland", hypr1},
		{"sway inside niri", "wl-sway", "niri.sock", "sway.sock", "", "sway", "sway.sock"},
		{"niri inside sway", "wl-niri", "niri.sock", "sway.sock", "", "niri", "niri.sock"},
		{"niri inside Hyprland", "wl-niri", "niri.sock", "", "one", "niri", "niri.sock"},
		{"sway inside Hyprland", "wl-sway", "", "sway.sock", "one", "sway", "sway.sock"},
		{"Hyprland inside the others", "wl-hypr", "niri.sock", "sway.sock", "one", "hyprland", hypr1},
		{"Hyprland inside Hyprland", "wl-hypr2", "", "", "two", "hyprland", hypr2},
		{"another one inside all", "wl-other", "niri.sock", "sway.sock", "one", "", ""},
		{"another one inside Hyprland", "wl-other", "", "", "one", "", ""},
		{"sway without SWAYSOCK", "wl-sway2", "", "", "", "sway", ""},
		{"a SWAYSOCK of the last session", "wl-sway2", "", "gone.sock", "", "sway", ""},
		{"Hyprland without its signature", "wl-hypr2", "", "", "", "hyprland", hypr2},
		{"a signature of the last session", "wl-hypr", "", "", "over", "hyprland", hypr1},
		{"the signature of another session", "wl-hypr", "", "", "two", "hyprland", hypr1},
		{"a signature that is a path", "gone", "", "", "../hypr/one", "", ""},
		{"no display yet, niri", "", "niri.sock", "", "", "niri", "niri.sock"},
		{"no display yet, sway", "gone", "", "sway.sock", "", "sway", "sway.sock"},
		{"no display yet, Hyprland", "gone", "", "", "one", "hyprland", hypr1},
		{"no display and a session that is over", "gone", "", "", "over", "", ""},
		{"no display and two of them", "gone", "niri.sock", "", "one", "", ""},
		{"nothing", "", "", "", "", "", ""},
	} {
		env := map[string]string{"XDG_RUNTIME_DIR": dir, "WAYLAND_DISPLAY": tt.display, "HYPRLAND_INSTANCE_SIGNATURE": tt.hypr}
		if tt.niri != "" {
			env["NIRI_SOCKET"] = at(tt.niri)
		}
		if tt.sway != "" {
			env["SWAYSOCK"] = at(tt.sway)
		}
		s := Find(func(k string) string { return env[k] })
		socket := ""
		switch c := s.Windows.(type) {
		case *niri.Client:
			socket = c.Socket
		case *sway.Client:
			socket = c.Socket
		case *hyprland.Client:
			socket = c.Socket
		}
		if s.Name != tt.want || tt.socket != "" && socket != at(tt.socket) {
			t.Errorf("%s: %q at %q", tt.name, s.Name, socket)
		}
	}
}

func TestOtherCompositorSaysSo(t *testing.T) {
	w := Find(func(string) string { return "" }).Windows
	if _, err := w.List(context.Background()); !errors.Is(err, ErrNoWindows) {
		t.Error(err)
	}
	if err := w.Focus(context.Background(), "sway:1"); !errors.Is(err, ErrNoWindows) {
		t.Error(err)
	}
}
