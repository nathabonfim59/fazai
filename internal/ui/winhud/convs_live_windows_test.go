package winhud

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/winsys/wintest"
)

// TestLiveConvsWindow drives the conversations window on a real desktop with real clicks and keys:
// first the user's, then fazai's own under its guard.
func TestLiveConvsWindow(t *testing.T) {
	wintest.RequireLiveInput(t)
	if err := win32.EnableDPIAwareness(); err != nil {
		t.Log("DPI awareness:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	in := win32.NewInput()
	t.Cleanup(func() { _ = in.ReleaseAll(context.Background()) })

	past := newConvCtl()
	past.Controller = fake.New()
	for i := range 40 {
		past.list = append(past.list, convMessage3(i+3, fmt.Sprintf("An older request, number %d", i+1)))
	}
	past.list[1].Messages = append(past.list[1].Messages,
		core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{ID: "cmd", Tool: "run_command", Title: "Ran a command", Detail: "ls -la /srv/{photos}\n" + strings.Repeat("echo another line of the command\n", 30) + "sort -k5", Status: core.StepOK}},
		core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{ID: "bad", Title: "Clicked Reserve", Error: "The button went away", Status: core.StepFailed}})
	for i := range 60 {
		past.list[2].Messages = append(past.list[2].Messages, core.Message{Role: core.RoleAssistant, Text: fmt.Sprintf("Paragraph %d of a long conversation. ", i) + strings.Repeat("It goes on. ", 12), At: convNow})
	}

	h := New()
	runCtx, stop := context.WithCancel(ctx)
	ran := make(chan error, 1)
	go func() { ran <- h.Run(runCtx, past) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-ran:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Run did not return")
		}
	})
	w := h.prefs.convs
	on := func(fn func()) {
		t.Helper()
		done := make(chan struct{})
		if err := h.prefs.q.post(func() { defer close(done); fn() }); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("settings thread stuck")
		}
	}
	settle := func() { time.Sleep(300 * time.Millisecond) }
	is := func(ok func() bool) func() bool {
		return func() (yes bool) { on(func() { yes = w.form != nil && ok() }); return yes }
	}
	shows := func(c convPart) bool { return is(func() bool { return shown(w.ctls[c]) })() }
	clickAt := func(x, y int32) {
		t.Helper()
		if err := in.Click(ctx, desktop.Point{X: float64(x), Y: float64(y)}, desktop.ButtonLeft, 1); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	centre := func(c convPart) (int32, int32) {
		var r rect
		on(func() { r = windowRect(w.ctls[c]) })
		return (r.left + r.right) / 2, (r.top + r.bottom) / 2
	}
	click := func(c convPart) { t.Helper(); clickAt(centre(c)) }
	row := func(n int) {
		t.Helper()
		var r rect
		on(func() { r = windowRect(w.ctls[conversations.PartList]) })
		clickAt(r.left+60, r.top+int32(w.item*n+w.item/2)+2)
	}
	key := func(chord ...string) {
		t.Helper()
		if err := in.Keys(ctx, chord); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	focus := func() (c convPart) { on(func() { c = w.focused() }); return c }
	said := func() (s string) { on(func() { s = windowTextOf(w.winStory.hwnd) }); return s }
	visible := func() bool { return windows.IsWindowVisible(windows.HWND(w.hwnd)) }
	frame := func(scene string) {
		t.Helper()
		onHUDThread(t, h, func() { call(procSetWindowDisplayAffinity, w.hwnd, 0) })
		time.Sleep(200 * time.Millisecond)
		s := &win32.Screen{GDIOnly: true}
		c, err := s.Capture(ctx, "")
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		r := windowRect(w.hwnd)
		img := image.NewNRGBA(image.Rect(0, 0, int(r.right-r.left), int(r.bottom-r.top)))
		for y := range img.Rect.Dy() {
			for x := range img.Rect.Dx() {
				img.Set(x, y, c.Image.At(int(r.left)+x, int(r.top)+y))
			}
		}
		onHUDThread(t, h, func() { _ = (win32OverlayPlatform{}).exclude(w.hwnd) })
		emitFrame(t, scene, img)
	}

	h.Show("conversations")
	sbWaitFor(ctx, t, "the window", is(func() bool { return shown(w.hwnd) && len(w.entries) == 43 }))
	settle()
	traceInput(t, on, w.since.Load, w.on.host.guarded, w.traced)
	frame("convs-01-open")

	row(1)
	sbWaitFor(ctx, t, "a conversation", func() bool { return strings.Contains(said(), "Ran a command") })
	frame("convs-02-steps")
	before := said()
	if strings.Contains(before, "sort -k5") {
		t.Error("a command starts open")
	}
	// A click on the step's link opens it, with the text around it where it was.
	var x, y int32
	on(func() {
		text := []rune(strings.ReplaceAll(windowTextOf(w.winStory.hwnd), "\r\n", "\n"))
		at := strings.Index(string(text), "Show more")
		if at < 0 {
			at = strings.Index(string(text), "Show")
		}
		if at < 0 {
			t.Errorf("no way to see more in %q", string(text))
			return
		}
		at = len([]rune(string(text)[:at])) + 2
		p := w.winStory.place(at)
		r := windowRect(w.winStory.hwnd)
		x, y = r.left+p.x+4, r.top+p.y+int32(w.line/2)+2
	})
	clickAt(x, y)
	sbWaitFor(ctx, t, "the step in full", func() bool { return strings.Contains(said(), "sort -k5") })
	frame("convs-03-step-open")

	row(2)
	sbWaitFor(ctx, t, "a long conversation", func() bool { return strings.Contains(said(), "Paragraph 59") })
	frame("convs-04-long")

	// The keyboard alone: the list, then Tab to the transcript and back out of it.
	row(2)
	key("down")
	sbWaitFor(ctx, t, "the next row", func() bool { return strings.Contains(said(), "Finished c3") })
	if got := focus(); got != conversations.PartList {
		t.Errorf("the arrow keys moved the focus to %d", got)
	}
	tab := func(back bool, stops ...convPart) {
		t.Helper()
		chord := []string{"tab"}
		if back {
			chord = []string{"shift", "tab"}
		}
		for _, want := range stops {
			key(chord...)
			if got := focus(); got != want {
				t.Errorf("%v goes to part %d, want %d", chord, got, want)
			}
		}
	}
	// Its only step has nothing more to show, so there is no "show every step in full".
	tab(false, conversations.PartDelete, conversations.PartTranscript, conversations.PartNew)
	tab(true, conversations.PartTranscript, conversations.PartDelete, conversations.PartList)

	// With the caret in a step that has more, its button comes after the text.
	row(0)
	key("down")
	sbWaitFor(ctx, t, "the conversation with a command", func() bool { return strings.Contains(said(), "Ran a command") })
	tab(false, conversations.PartDelete, conversations.PartFull, conversations.PartTranscript)
	key("ctrl", "home")
	if shows(conversations.PartStep) {
		t.Error("there is a step's button at the top")
	}
	for range 20 {
		if shows(conversations.PartStep) {
			break
		}
		key("down")
	}
	sbWaitFor(ctx, t, "the step's button", func() bool { return shows(conversations.PartStep) })
	tab(false, conversations.PartStep)
	was := strings.Contains(said(), "sort -k5")
	key("enter")
	if got := focus(); strings.Contains(said(), "sort -k5") == was || got != conversations.PartStep {
		t.Errorf("Enter on the step's button leaves the step as it was, or the focus is on %d", got)
	}
	tab(true, conversations.PartTranscript, conversations.PartFull, conversations.PartDelete, conversations.PartList)

	// Deleting asks, and Enter there deletes nothing.
	row(3)
	key("delete")
	frame("convs-05-question")
	if got := focus(); got != conversations.PartCancel {
		t.Fatalf("the focus is on %d", got)
	}
	key("enter")
	if shows(conversations.PartQuestion) || past.asked() != "" {
		t.Fatalf("Enter didn't cancel: asked for %q", past.asked())
	}
	click(conversations.PartDelete)
	px, py := centre(conversations.PartConfirm)
	if err := h.Overlay().PassThrough(ctx, func() error {
		if visible() {
			t.Error("the window stays up for fazai's input")
		}
		return in.Click(ctx, desktop.Point{X: float64(px), Y: float64(py)}, desktop.ButtonLeft, 1)
	}); err != nil {
		t.Fatal(err)
	}
	settle()
	if past.asked() != "" {
		t.Fatal("fazai deleted a conversation")
	}
	sbWaitFor(ctx, t, "the window back", visible)
	click(conversations.PartConfirm)
	sbWaitFor(ctx, t, "the user's own yes", func() bool { return past.asked() == "delete c3" })
	frame("convs-06-deleted")

	// Narrow: one at a time, and a click on the chosen row opens it.
	on(func() {
		r := windowRect(w.hwnd)
		move(w.hwnd, pxRect{int(r.left), int(r.top), int(r.left) + 420, int(r.bottom)})
	})
	settle()
	if shows(conversations.PartBack) {
		key("escape")
	}
	frame("convs-07-narrow-list")
	row(1)
	sbWaitFor(ctx, t, "the conversation alone", func() bool { return shows(conversations.PartBack) && !shows(conversations.PartList) })
	frame("convs-08-narrow-conversation")
	key("escape")
	if !visible() || !shows(conversations.PartList) {
		t.Fatal("Esc didn't go back to the list")
	}
	key("escape")
	sbWaitFor(ctx, t, "Esc", func() bool { return !visible() })
}
