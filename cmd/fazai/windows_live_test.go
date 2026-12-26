//go:build linux

package main

// Opt-in live test of windows, focus_window, elements, click_element and set_text under sway and
// Hyprland, with real GTK windows (Wayland and X11) that write down what reaches them. It gets
// everything from desktopBackends, as the daemon does. What only the compositor can do, such as
// making tabs, is in windows_wm_live_test.go. Run it on Boat only:
//
//	scripts/ci.sh env FAZAI_LIVE_UI=1 internal/ui/testdata/live-outputs.sh windows
//	scripts/ci.sh env FAZAI_LIVE_UI=1 internal/ui/testdata/live-hyprland.sh windows

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/ui/layershell"
	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

func init() {
	if os.Getenv("FAZAI_TEST_HELPER") == "window-app" {
		os.Exit(runWindowApp(os.Getenv("FAZAI_WINDOW_TITLE"), os.Getenv("FAZAI_WINDOW_LOG")))
	}
}

// runWindowApp shows one window with a field and a button, and logs a line for every click (where
// it landed in the window), press of the button and change of the text.
func runWindowApp(title, log string) int {
	say := func(format string, args ...any) {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, format+"\n", args...)
			f.Close()
		}
	}
	app := gtk.NewApplication("dev.fazai."+title, gio.ApplicationNonUnique)
	app.ConnectActivate(func() {
		win := gtk.NewApplicationWindow(app)
		win.SetTitle("Window " + title)
		win.SetDefaultSize(400, 260)
		box := gtk.NewBox(gtk.OrientationVertical, 12)
		box.SetMarginTop(80)
		box.SetMarginStart(40)
		box.SetHAlign(gtk.AlignStart)
		entry := gtk.NewEntry()
		entry.ConnectChanged(func() { say("text %s", entry.Text()) })
		button := gtk.NewButtonWithLabel("Press " + title)
		button.ConnectClicked(func() { say("pressed") })
		box.Append(entry)
		box.Append(button)
		win.SetChild(box)
		click := gtk.NewGestureClick()
		click.SetPropagationPhase(gtk.PhaseCapture)
		click.ConnectPressed(func(_ int, x, y float64) { say("click %.1f %.1f", x, y) })
		win.AddController(click)
		if title == "Capsule" { // like fazai's own: above the windows, and it takes the keyboard
			win.ConnectMap(func() { say("mapped") })
			layershell.Init(&win.Window, "fazai-windows-test")
			layershell.SetLayer(&win.Window, layershell.LayerOverlay)
			layershell.SetKeyboard(&win.Window, layershell.KeyboardExclusive)
		}
		win.Present()
	})
	return app.Run(nil)
}

type windowRig struct {
	t    *testing.T
	env  uitest.OutputEnv
	wm   liveWM
	be   backends
	reg  *tools.Registry
	logs map[string]string
}

func (r *windowRig) until(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("not reached: %s\n%s", what, r.call("windows", nil))
		}
	}
}

// call runs a tool the way the agent does.
func (r *windowRig) call(name string, args map[string]any) string {
	r.t.Helper()
	s, err := r.try(name, args)
	if err != nil {
		r.t.Fatalf("%s %v: %v", name, args, err)
	}
	return s
}

func (r *windowRig) try(name string, args map[string]any) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, _ := json.Marshal(args)
	if args == nil {
		raw = []byte("{}")
	}
	p, err := r.reg.Prepare(ctx, name, raw)
	if err != nil {
		return "", err
	}
	res, err := p.Run(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text)
	}
	if res.IsError {
		return "", fmt.Errorf("%s", b.String())
	}
	return b.String(), nil
}

func (r *windowRig) window(title string) desktop.Window {
	r.t.Helper()
	ws, err := r.be.Windows.List(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	for _, w := range ws {
		if w.Title == "Window "+title {
			return w
		}
	}
	return desktop.Window{}
}

// start opens a window on the focused workspace and waits until the compositor shows it.
func (r *windowRig) start(title string, env ...string) desktop.Window {
	r.t.Helper()
	pid, _ := r.launch(title, env...)
	r.until(title+" opens", func() bool { return r.window(title).PID == pid })
	time.Sleep(300 * time.Millisecond) // its first frames
	return r.window(title)
}

func (r *windowRig) launch(title string, env ...string) (pid int, stop func()) {
	r.t.Helper()
	r.logs[title] = filepath.Join(r.t.TempDir(), title)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(append(os.Environ(), "FAZAI_TEST_HELPER=window-app", "FAZAI_WINDOW_TITLE="+title,
		"FAZAI_WINDOW_LOG="+r.logs[title], "GSK_RENDERER=cairo", "GTK_A11Y=atspi"), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	stop = sync.OnceFunc(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if r.t.Failed() {
			r.t.Logf("%s: %s", title, out.String())
		}
	})
	r.t.Cleanup(stop)
	return cmd.Process.Pid, stop
}

func (r *windowRig) logged(title string) string {
	b, _ := os.ReadFile(r.logs[title])
	return string(b)
}

// landed clicks at a place of the window and has the window say where that was, so Bounds is
// checked against the application itself and not against another number of the compositor's.
func (r *windowRig) landed(title string) {
	r.t.Helper()
	w := r.window(title)
	if w.Bounds.Empty() {
		r.t.Fatalf("%s has no bounds: %+v", title, w)
	}
	before := len(r.logged(title))
	x, y := math.Round(w.Bounds.W/2), 30.0
	if err := r.be.Input.Click(context.Background(), desktop.Point{X: w.Bounds.X + x, Y: w.Bounds.Y + y}, desktop.ButtonLeft, 1); err != nil {
		r.t.Fatal(err)
	}
	r.until("a click in "+title, func() bool { return strings.Contains(r.logged(title)[before:], "click") })
	var gx, gy float64
	fmt.Sscanf(r.logged(title)[before:], "click %f %f", &gx, &gy)
	if math.Abs(gx-x) > 1.5 || math.Abs(gy-y) > 1.5 {
		r.t.Errorf("%s: a click at %g,%g of its bounds %+v landed at %g,%g", title, x, y, w.Bounds, gx, gy)
	}
	r.t.Logf("%s: bounds %+v on %s, click %g,%g landed at %g,%g", title, w.Bounds, w.Output, x, y, gx, gy)
}

func (r *windowRig) focus(title string) {
	r.t.Helper()
	r.call("focus_window", map[string]any{"id": r.window(title).ID})
	if w := r.window(title); !w.Focused || w.Bounds.Empty() {
		r.t.Fatalf("after focus_window: %+v", w)
	}
}

var (
	liveSnapshot = regexp.MustCompile(`Snapshot: (\S+)`)
	liveButton   = regexp.MustCompile(`ref=(\d+) .*name="Press (\w+)".* bounds=\(([-\d.]+),([-\d.]+) ([\d.]+)x([\d.]+)\)`)
	liveField    = regexp.MustCompile(`ref=(\d+) .*states=\[[^\]]*editable`)
)

// elements reads the focused window's elements, sets the field, and presses the button both by its
// ref and with the pointer in the middle of its bounds.
func (r *windowRig) elements(title string) {
	r.t.Helper()
	r.focus(title)
	var out string
	r.until("elements of "+title, func() bool {
		s, err := r.try("elements", nil)
		if err != nil {
			s = err.Error()
		}
		out = s
		return strings.Contains(s, "Press "+title)
	})
	snap, button, field := liveSnapshot.FindStringSubmatch(out), liveButton.FindStringSubmatch(out), liveField.FindStringSubmatch(out)
	if snap == nil || button == nil || field == nil || button[2] != title {
		r.t.Fatalf("elements of %s lack the button's bounds or the field:\n%s", title, out)
	}
	r.call("set_text", map[string]any{"snapshot": snap[1], "ref": json.Number(field[1]), "text": "olá " + title})
	r.until("the text in "+title, func() bool { return strings.Contains(r.logged(title), "text olá "+title+"\n") })
	presses := func() int { return strings.Count(r.logged(title), "pressed") }
	n := presses()
	if s, err := r.try("click_element", map[string]any{"snapshot": snap[1], "ref": json.Number(button[1])}); err != nil {
		// Setting the text may have made the snapshot stale; the agent looks again, too.
		out = r.call("elements", nil)
		snap, button = liveSnapshot.FindStringSubmatch(out), liveButton.FindStringSubmatch(out)
		r.call("click_element", map[string]any{"snapshot": snap[1], "ref": json.Number(button[1])})
	} else {
		r.t.Log(s)
	}
	r.until("click_element in "+title, func() bool { return presses() == n+1 })
	var b desktop.Rect
	fmt.Sscan(strings.Join(button[3:7], " "), &b.X, &b.Y, &b.W, &b.H)
	if err := r.be.Input.Click(context.Background(), desktop.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}, desktop.ButtonLeft, 1); err != nil {
		r.t.Fatal(err)
	}
	r.until(fmt.Sprintf("a pointer click at the bounds %+v of the button in %s", b, title), func() bool { return presses() == n+2 })
}

// typed puts text into the window's field with keys or the input method, as the type tool does.
func (r *windowRig) typed(title string) {
	r.t.Helper()
	ctx := context.Background()
	r.focus(title)
	b := r.window(title).Bounds
	if err := r.be.Input.Click(ctx, desktop.Point{X: b.X + 80, Y: b.Y + 97}, desktop.ButtonLeft, 1); err != nil {
		r.t.Fatal(err)
	}
	if err := r.be.Input.Keys(ctx, []string{"ctrl", "a"}); err != nil {
		r.t.Fatal(err)
	}
	if err := r.be.Input.Type(ctx, "Ação 5€ "+title); err != nil {
		r.t.Fatal(err)
	}
	r.until("typing in "+title+": "+r.logged(title), func() bool { return strings.HasSuffix(r.logged(title), "text Ação 5€ "+title+"\n") })
}

// sameAsGrim compares fazai's picture of a monitor with grim's, which has its own code for the
// scale and the rotation.
func (r *windowRig) sameAsGrim(output string) {
	r.t.Helper()
	got, err := r.be.Screen.Capture(context.Background(), output)
	if err != nil {
		r.t.Fatal(err)
	}
	file := filepath.Join(r.t.TempDir(), "grim.ppm")
	if out, err := exec.Command("grim", "-t", "ppm", "-s", fmt.Sprint(got.Output.Scale), "-o", output, file).CombinedOutput(); err != nil {
		r.t.Fatalf("grim: %v: %s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		r.t.Fatal(err)
	}
	var w, h, depth int
	if _, err := fmt.Sscanf(string(data[:min(len(data), 40)]), "P6\n%d %d\n%d", &w, &h, &depth); err != nil {
		r.t.Fatal(err)
	}
	data = data[len(data)-3*w*h:]
	b := got.Image.Bounds()
	if b.Dx() != w || b.Dy() != h {
		r.t.Errorf("%s: fazai's picture is %v, grim's %dx%d (%+v)", output, b.Size(), w, h, got.Output)
		return
	}
	differ := 0
	for y := range h {
		for x := range w {
			c, g := got.Image.RGBAAt(b.Min.X+x, b.Min.Y+y), data[3*(y*w+x):]
			if d := func(a, b byte) bool { return max(a, b)-min(a, b) > 24 }; d(c.R, g[0]) || d(c.G, g[1]) || d(c.B, g[2]) {
				differ++
			}
		}
	}
	r.t.Logf("%s: %d of %d pixels differ from grim's", output, differ, w*h)
	if differ > w*h/100 {
		r.t.Errorf("%s: fazai's picture isn't grim's: %d of %d pixels differ", output, differ, w*h)
	}
}

func (r *windowRig) shoot(scene string) {
	r.t.Helper()
	for _, o := range r.env.Names() {
		if out, err := exec.Command("grim", "-o", o, filepath.Join(r.env.Dir, uitest.PNGName(scene, o))).CombinedOutput(); err != nil {
			r.t.Errorf("grim %s: %v: %s", o, err, out)
		}
	}
}

func TestLiveWindows(t *testing.T) {
	uitest.Live(t)
	env := uitest.RequireLiveOutputs(t)

	// As in a compositor started inside niri: the outer NIRI_SOCKET is still there, and answers.
	outer, err := net.Listen("unix", filepath.Join(t.TempDir(), "niri.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Close()
	t.Setenv("NIRI_SOCKET", outer.Addr().String())

	r := &windowRig{t: t, env: env, be: desktopBackends(), logs: map[string]string{}}
	r.wm = newLiveWM(r)
	defer r.be.Input.ReleaseAll(context.Background())
	if r.reg, err = tools.New(tools.Dependencies{Screen: r.be.Screen, Input: r.be.Input, Windows: r.be.Windows, A11y: r.be.A11y}); err != nil {
		t.Fatal(err)
	}
	if s := r.call("windows", nil); s != "No windows.\n" {
		t.Fatalf("windows on an empty desktop: %q", s)
	}
	if _, err := r.try("elements", nil); err == nil || !strings.Contains(err.Error(), "no window has focus") {
		t.Errorf("elements without a window: %v", err)
	}
	// Create the pointer and the keyboard before any window maps.
	if err := r.be.Input.Move(context.Background(), desktop.Point{X: 10, Y: 10}); err != nil {
		t.Fatal(err)
	}
	output := func(want string) {
		t.Helper()
		if o, err := r.be.Windows.FocusedOutput(context.Background()); o != want || err != nil {
			t.Errorf("focused output %q (%v), want %s", o, err, want)
		}
	}

	// Two tiled windows on the scaled monitor, then as tabs.
	output(env.Focus)
	r.start("A")
	r.start("B")
	r.landed("A")
	r.landed("B")
	r.elements("A")
	r.wm.tabs()
	r.until("the tab behind has no bounds", func() bool { return r.window("B").Bounds.Empty() && !r.window("A").Bounds.Empty() })
	r.focus("B")
	r.landed("B")
	if w := r.window("A"); !w.Bounds.Empty() || w.Focused {
		t.Errorf("A is behind B: %+v", w)
	}
	r.elements("A")

	// A floating window left of the origin.
	r.wm.focusOutput("HEADLESS-3")
	r.start("C")
	r.wm.float()
	r.until("C floats", func() bool { w := r.window("C"); return w.Floating && w.Bounds.X < -800 && w.Bounds.Y >= 200 })
	r.landed("C")
	r.elements("C")
	output("HEADLESS-3")

	// An X11 window, on a monitor with a broken scale.
	r.wm.focusOutput("HEADLESS-2")
	r.wm.rescale()
	display := filepath.Join(t.TempDir(), "display")
	r.wm.exec("printf %s $DISPLAY > " + display)
	r.until("Xwayland's display", func() bool { b, _ := os.ReadFile(display); return len(b) > 0 })
	x, _ := os.ReadFile(display)
	w := r.start("X", "GDK_BACKEND=x11", "DISPLAY="+string(x), "WAYLAND_DISPLAY=")
	if !r.wm.anyX11() || w.AppID == "" || w.Output != "HEADLESS-2" {
		t.Errorf("the X11 window: %+v", w)
	}
	r.landed("X")
	r.elements("X")
	// A Wayland one beside it, and what fazai sees of a monitor that is scaled, or on its side.
	r.start("D")
	r.landed("D")
	r.typed("D")
	r.typed("X")
	r.sameAsGrim("HEADLESS-2")
	r.shoot("windows")

	// A hidden workspace and the scratchpad.
	r.wm.otherWorkspace()
	if w := r.window("X"); !w.Bounds.Empty() || w.Workspace == "other" {
		t.Errorf("X on a hidden workspace: %+v", w)
	}
	r.focus("X")
	output("HEADLESS-2")
	r.focus("C")
	r.wm.stash()
	r.until("C is put away", func() bool { return r.window("C").Bounds.Empty() })
	if w := r.window("C"); !r.wm.stashed(w) || w.Focused {
		t.Errorf("C put away: %+v", w)
	}
	r.focus("C")
	r.landed("C")

	// Behind a full-screen window.
	r.focus("A")
	r.wm.untabs()
	r.wm.fullscreen()
	r.until("B behind the full screen", func() bool { return r.window("B").Bounds.Empty() })
	r.landed("A")
	r.focus("B")
	r.landed("B")

	// While a capsule has the keyboard to itself, the window under it still counts as focused.
	// focus_window works on, or says what is in the way.
	_, stop := r.launch("Capsule")
	r.until("the capsule gets the keyboard", r.wm.capsuleHasKeyboard)
	if w, ok, err := r.be.Windows.Focused(context.Background()); err != nil || !ok || w.Title != "Window B" {
		t.Errorf("focused under the capsule: %+v, %v, %v", w, ok, err)
	}
	output(env.Focus)
	if r.wm.focusUnderCapsule() {
		r.focus("C")
		output("HEADLESS-3")
		r.focus("B")
	} else if _, err := r.try("focus_window", map[string]any{"id": r.window("C").ID}); err == nil || !strings.Contains(err.Error(), "holding the keyboard") {
		t.Errorf("focus under the capsule: %v", err)
	}
	r.shoot("windows-capsule")
	stop()
	r.until("the keyboard is free again", func() bool { return r.be.Windows.Focus(context.Background(), r.window("C").ID) == nil })
	r.focus("B")

	// A window that closed.
	id := r.window("B").ID
	r.wm.close(id)
	r.until("B closes", func() bool { return r.window("B").ID == "" })
	if err := r.be.Windows.Focus(context.Background(), id); err == nil || !strings.Contains(err.Error(), ": focus "+id) {
		t.Errorf("focusing a closed window: %v", err)
	}
	t.Log("\n" + r.call("windows", nil))
	r.shoot("windows-end")
}
