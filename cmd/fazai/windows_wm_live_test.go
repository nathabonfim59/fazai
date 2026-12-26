//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/desktop"
)

// liveWM is what TestLiveWindows asks of the private compositor itself, where fazai has no part.
type liveWM interface {
	tabs()   // puts the windows of the focused workspace on top of each other, the focused one in front
	untabs() // and side by side again
	focusOutput(name string)
	float()   // the focused window: 420x300 at -900,200
	rescale() // HEADLESS-2 to 1.25
	exec(shell string)
	anyX11() bool
	otherWorkspace() // shows an empty one
	stash()          // hides the focused window
	stashed(desktop.Window) bool
	fullscreen() // the focused window
	capsuleHasKeyboard() bool
	focusUnderCapsule() bool // whether a window can get the focus then
	close(id string)
}

func newLiveWM(r *windowRig) liveWM {
	if r.env.Hyprland == "" {
		return swayWM{r}
	}
	h := hyprWM{windowRig: r}
	// Only a Hyprland that speaks Lua can evaluate it.
	h.lua = strings.TrimSpace(h.ctl("eval", "return")) == "ok"
	r.t.Logf("Hyprland: %s; Lua: %v", strings.SplitN(h.ctl("version"), "\n", 2)[0], h.lua)
	return h
}

type swayWM struct{ *windowRig }

func (s swayWM) msg(args ...string) string {
	s.t.Helper()
	out, err := exec.Command("swaymsg", append([]string{"-s", s.env.SwaySock, "-r"}, args...)...).CombinedOutput()
	if err != nil {
		s.t.Fatalf("swaymsg %q: %v: %s", args, err, out)
	}
	return string(out)
}

func (s swayWM) tabs()                   { s.msg("layout tabbed") }
func (s swayWM) untabs()                 { s.msg("layout splith") }
func (s swayWM) focusOutput(name string) { s.msg("focus output " + name) }
func (s swayWM) float() {
	s.msg("floating enable, border normal, resize set 420 300, move absolute position -900 200")
}
func (s swayWM) rescale()          { s.msg("output HEADLESS-2 scale 1.25") }
func (s swayWM) exec(shell string) { s.msg("exec " + shell) }
func (s swayWM) anyX11() bool {
	return strings.Contains(s.msg("-t", "get_tree"), `"shell": "xwayland"`)
}
func (s swayWM) otherWorkspace() { s.msg("workspace other") }
func (s swayWM) stash()          { s.msg("move scratchpad") }
func (s swayWM) stashed(w desktop.Window) bool {
	return w.Workspace == "scratchpad" && w.Output == ""
}
func (s swayWM) fullscreen() { s.msg("fullscreen enable") }
func (s swayWM) capsuleHasKeyboard() bool {
	return !strings.Contains(s.msg("-t", "get_tree"), `"focused": true`)
}
func (s swayWM) close(id string) { s.msg("[con_id=" + strings.TrimPrefix(id, "sway:") + "] kill") }

// hyprWM drives Hyprland in Lua, or in the words it had before.
type hyprWM struct {
	*windowRig
	lua bool
}

func (h hyprWM) ctl(args ...string) string {
	h.t.Helper()
	out, err := exec.Command("hyprctl", append([]string{"-i", h.env.Hyprland}, args...)...).CombinedOutput()
	if err != nil {
		h.t.Fatalf("hyprctl %q: %v: %s", args, err, out)
	}
	return string(out)
}

func (h hyprWM) do(lua, words string) {
	h.t.Helper()
	command := words
	if h.lua {
		command = lua
	}
	if s := strings.TrimSpace(h.ctl("dispatch", command)); s != "ok" {
		h.t.Fatalf("dispatch %s: %s", command, s)
	}
}

func (h hyprWM) tabs() {
	h.do(`hl.dsp.group.toggle()`, "togglegroup")
	h.focus("B")
	side := "l"
	if h.window("B").Bounds.X < h.window("A").Bounds.X {
		side = "r"
	}
	h.do(fmt.Sprintf("hl.dsp.window.move({ into_group = %q })", side), "moveintogroup "+side)
	h.focus("A")
}

func (h hyprWM) untabs() { h.do(`hl.dsp.window.move({ out_of_group = true })`, "moveoutofgroup") }

func (h hyprWM) focusOutput(name string) {
	h.do(fmt.Sprintf("hl.dsp.focus({ monitor = %q })", name), "focusmonitor "+name)
}

func (h hyprWM) float() {
	h.do(`hl.dsp.window.float({ action = "enable" })`, "setfloating")
	h.do(`hl.dsp.window.resize({ x = 420, y = 300 })`, "resizeactive exact 420 300")
	h.do(`hl.dsp.window.move({ x = -900, y = 200 })`, "moveactive exact -900 200")
}

func (h hyprWM) rescale() {
	const words, lua = "HEADLESS-2,800x1280@60,800x0,1.25,transform,1",
		`hl.monitor({ output = "HEADLESS-2", mode = "800x1280@60", position = "800x0", scale = 1.25, transform = 1 })`
	reply := ""
	if h.lua {
		reply = h.ctl("eval", lua)
	} else {
		reply = h.ctl("keyword", "monitor", words)
	}
	if strings.TrimSpace(reply) != "ok" {
		h.t.Fatalf("scaling HEADLESS-2: %s", reply)
	}
}

func (h hyprWM) exec(shell string) {
	h.do(fmt.Sprintf("hl.dsp.exec_cmd(%q)", shell), "exec "+shell)
}

func (h hyprWM) anyX11() bool { return strings.Contains(h.ctl("-j", "clients"), `"xwayland": true`) }

func (h hyprWM) otherWorkspace() {
	h.do(`hl.dsp.focus({ workspace = "name:other" })`, "workspace name:other")
}

func (h hyprWM) stash() {
	h.do(`hl.dsp.window.move({ workspace = "special:away", follow = false })`, "movetoworkspacesilent special:away")
}
func (h hyprWM) stashed(w desktop.Window) bool { return w.Workspace == "special:away" }
func (h hyprWM) fullscreen() {
	h.do(`hl.dsp.window.fullscreen({ mode = "fullscreen" })`, "fullscreen 0")
}

// capsuleHasKeyboard: Hyprland doesn't tell which surface has the keyboard, only that the layer is
// there; it gives it the keyboard as it maps.
func (h hyprWM) capsuleHasKeyboard() bool {
	if !strings.Contains(h.ctl("-j", "layers"), `"fazai-windows-test"`) {
		return false
	}
	time.Sleep(300 * time.Millisecond)
	var active struct{ Title string }
	json.Unmarshal([]byte(h.ctl("-j", "activewindow")), &active)
	h.t.Logf("under the capsule Hyprland's active window is %q", active.Title)
	return true
}

func (h hyprWM) close(id string) {
	address, _, _ := strings.Cut(strings.TrimPrefix(id, "hyprland:"), ".")
	h.do(fmt.Sprintf("hl.dsp.window.close({ window = %q })", "address:"+address), "closewindow address:"+address)
}

func (swayWM) focusUnderCapsule() bool { return true }
func (hyprWM) focusUnderCapsule() bool { return false }
