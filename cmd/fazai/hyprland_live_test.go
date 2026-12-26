//go:build linux

package main

// Opt-in live tests of what only Hyprland has, in the private one of live-hyprland.sh (Boat only).

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/desktop/hyprland"
	"github.com/nathabonfim59/fazai/internal/health"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

func requireHyprland(t *testing.T) (*windowRig, hyprWM) {
	t.Helper()
	uitest.Live(t)
	env := uitest.RequireLiveOutputs(t)
	if env.Hyprland == "" {
		t.Fatal("not a private Hyprland")
	}
	r := &windowRig{t: t, env: env, be: desktopBackends(), logs: map[string]string{}}
	t.Cleanup(func() { r.be.Input.ReleaseAll(context.Background()) })
	var err error
	if r.reg, err = tools.New(tools.Dependencies{Screen: r.be.Screen, Input: r.be.Input, Windows: r.be.Windows, A11y: r.be.A11y}); err != nil {
		t.Fatal(err)
	}
	return r, newLiveWM(r).(hyprWM)
}

// With enforce_permissions on, a program that was refused gets a black picture, and one that is
// being asked about gets none. The agent has to be told so in both cases.
func TestLiveHyprlandRefuses(t *testing.T) {
	for name, want := range map[string]error{"refused": hyprland.ErrCaptureRefused, "asked": hyprland.ErrCaptureAsked} {
		t.Run(name, func(t *testing.T) {
			r, _ := requireHyprland(t)
			got, err := r.be.Screen.Capture(context.Background(), "")
			if !errors.Is(err, want) || got.Image != nil {
				t.Errorf("capture: %v, want %v; picture %v", err, want, got.Image != nil)
				if got.Image != nil {
					_ = uitest.WriteCapture(r.env.Dir, name, got)
				}
			}
			if name == "refused" { // on a monitor on its side the line stands otherwise
				if _, err := r.be.Screen.Capture(context.Background(), "HEADLESS-2"); !errors.Is(err, want) {
					t.Errorf("the rotated monitor: %v", err)
				}
				if _, err := r.try("screenshot", nil); err == nil || !strings.Contains(err.Error(), "doesn't let fazai see the screen") {
					t.Errorf("screenshot: %v", err)
				}
			}
			t.Log(err)
			if out, err := r.be.Screen.Outputs(context.Background()); err != nil || len(out) != 3 {
				t.Errorf("monitors: %v, %v", out, err)
			}
			rep := (&health.Checker{Probes: desktopProbes()}).Run(context.Background())
			if c, _ := rep.Result(health.Capture); c.Status != health.OK || !strings.Contains(c.Summary, "allow fazai") {
				t.Errorf("doctor: %+v", c)
			}
		})
	}
}

// The shortcuts of packaging, pressed on a virtual keyboard: Hyprland runs a fazai that only writes
// down what it was asked.
func TestLiveHyprlandBinds(t *testing.T) {
	r, h := requireHyprland(t)
	log := os.Getenv("FAZAI_LIVE_COMMANDS")
	if log == "" {
		t.Fatal("FAZAI_LIVE_COMMANDS names no file")
	}
	file := "../../packaging/hyprland-binds.conf"
	if h.lua {
		file = "../../packaging/hyprland-binds.lua"
	}
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		t.Fatal(err)
	}
	var toggle, hold []string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		commented := strings.TrimSpace(strings.TrimLeft(line, "-#"))
		if !strings.HasPrefix(commented, "hl.bind(") && !strings.HasPrefix(commented, "bind = ") && !strings.HasPrefix(commented, "bindr = ") {
			continue
		}
		if commented == line {
			toggle = append(toggle, line)
		} else if strings.Contains(line, "talk st") {
			hold = append(hold, commented)
		}
	}
	if len(toggle) != 2 || len(hold) != 2 {
		t.Fatalf("shortcuts in %s: %q, %q", file, toggle, hold)
	}
	bind := func(lines []string) {
		t.Helper()
		if h.lua {
			if s := strings.TrimSpace(h.ctl("eval", `hl.unbind("all")`)); s != "ok" {
				t.Logf("unbind: %s", s)
			}
		} else {
			h.ctl("keyword", "unbind", "SUPER ALT, space")
		}
		for _, l := range lines {
			s := ""
			if h.lua {
				s = h.ctl("eval", l)
			} else {
				word, rest, _ := strings.Cut(l, " = ")
				s = h.ctl("keyword", word, rest)
			}
			if strings.TrimSpace(s) != "ok" {
				t.Fatalf("%s: %s", l, s)
			}
		}
	}
	press := func(key string, want ...string) {
		t.Helper()
		os.Remove(log)
		if err := r.be.Input.Keys(context.Background(), []string{"super", "alt", key}); err != nil {
			t.Fatal(err)
		}
		var got []string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && len(got) < len(want); time.Sleep(50 * time.Millisecond) {
			b, _ := os.ReadFile(log)
			got = strings.Split(strings.TrimSpace(string(b)), "\n")
		}
		time.Sleep(300 * time.Millisecond) // and nothing more
		b, _ := os.ReadFile(log)
		got = strings.Split(strings.TrimSpace(string(b)), "\n")
		slices.Sort(got) // start and stop are two processes, which may finish in either order
		if !slices.Equal(got, want) {
			t.Errorf("%s ran %q, want %q", key, got, want)
		}
	}
	if err := r.be.Input.Keys(context.Background(), []string{"shift"}); err != nil {
		t.Logf("first key: %v", err)
	}
	bind(toggle)
	press("space", "ctl talk")
	press("enter", "ctl show hud")
	bind(hold)
	press("space", "ctl talk start", "ctl talk stop")

	if _, err := exec.LookPath("wtype"); err != nil {
		t.Log("letting go of the modifiers first isn't tested: wtype isn't installed")
		return
	}
	// wtype brings a keymap of its own, and Hyprland goes by the usual one unless told otherwise.
	if h.lua {
		h.ctl("eval", "hl.config({ input = { resolve_binds_by_sym = true } })")
	} else {
		h.ctl("keyword", "input:resolve_binds_by_sym", "1")
	}
	bind(hold)
	os.Remove(log)
	if out, err := exec.Command("wtype", "-M", "logo", "-M", "alt", "-P", "space", "-s", "300", "-m", "alt", "-m", "logo", "-s", "300", "-p", "space").CombinedOutput(); err != nil {
		t.Fatalf("wtype: %v: %s", err, out)
	}
	time.Sleep(time.Second)
	b, _ := os.ReadFile(log)
	t.Logf("modifiers let go first: %q", b)
	if !h.lua {
		return // up to 0.56 the stop never comes, which is what the packaged file warns about
	}
	if !strings.Contains(string(b), "ctl talk start") || !strings.Contains(string(b), "ctl talk stop") {
		t.Errorf("letting go of the modifiers first never stops: %q", b)
	}
}
