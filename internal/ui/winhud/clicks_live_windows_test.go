package winhud

import (
	"context"
	"os"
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

// TestLiveEveryClickCounts clicks a step's link and the checkbox over it in turn for as long as
// FAZAI_LIVE_CLICKS says ("10m"), and expects each click to do its work. Before every other click on
// the link the window goes into captures and out again, as it does for the live tests' pictures.
func TestLiveEveryClickCounts(t *testing.T) {
	wintest.RequireLiveInput(t)
	if err := win32.EnableDPIAwareness(); err != nil {
		t.Log("DPI awareness:", err)
	}
	long := 30 * time.Second
	if s := os.Getenv("FAZAI_LIVE_CLICKS"); s != "" {
		var err error
		if long, err = time.ParseDuration(s); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), long+time.Minute)
	t.Cleanup(cancel)
	in := win32.NewInput()
	t.Cleanup(func() { _ = in.ReleaseAll(context.Background()) })

	past := newConvCtl()
	past.Controller = fake.New()
	past.list[0].Messages = append(past.list[0].Messages, core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{
		ID: "cmd", Tool: "run_command", Title: "Ran a command", Detail: strings.Repeat("echo a line of the command\n", 6) + "sort -k5", Status: core.StepOK}})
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
	open := func() (yes bool) {
		on(func() { yes = strings.Contains(windowTextOf(w.winStory.hwnd), "sort -k5") })
		return yes
	}
	h.Show("conversations")
	sbWaitFor(ctx, t, "the conversation", func() (yes bool) {
		on(func() {
			yes = w.form != nil && shown(w.hwnd) && strings.Contains(windowTextOf(w.winStory.hwnd), "Show more")
		})
		return yes
	})
	time.Sleep(300 * time.Millisecond)
	tr := traceInput(t, on, w.since.Load, w.on.host.guarded, w.traced)

	link := func() (at desktop.Point) {
		on(func() {
			text := []rune(strings.ReplaceAll(windowTextOf(w.winStory.hwnd), "\r\n", "\n"))
			before, _, _ := strings.Cut(string(text), "Show more")
			p := w.winStory.place(len([]rune(before)) + 2)
			r := windowRect(w.winStory.hwnd)
			at = desktop.Point{X: float64(r.left + p.x + 4), Y: float64(r.top + p.y + int32(w.line/2) + 2)}
		})
		return at
	}
	box := func() (at desktop.Point) {
		on(func() {
			r := windowRect(w.ctls[conversations.PartFull])
			at = desktop.Point{X: float64(r.left + 8), Y: float64(r.top+r.bottom) / 2}
		})
		return at
	}
	clicks, lost := 0, 0
	click := func(what string, at desktop.Point, want bool) {
		t.Helper()
		from := time.Now()
		if err := in.Click(ctx, at, desktop.ButtonLeft, 1); err != nil {
			t.Fatal(err)
		}
		clicks++
		for time.Since(from) < 2*time.Second {
			if open() == want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		lost++
		t.Errorf("click %d, on %s at %v, did nothing: %s", clicks, what, at, tr.recent(from))
		on(func() { w.form.pane.Click(conversations.PartFull, want); w.form.sync() }) // go on from where it should be
	}
	for end := time.Now().Add(long); time.Now().Before(end) && lost < 10; {
		at, what := link(), "the link"
		if clicks%4 == 0 {
			what = "the link, just after the window was in captures"
			onHUDThread(t, h, func() { call(procSetWindowDisplayAffinity, w.hwnd, 0) })
			time.Sleep(50 * time.Millisecond)
			onHUDThread(t, h, func() { _ = (win32OverlayPlatform{}).exclude(w.hwnd) })
		}
		click(what, at, true)
		click("the checkbox", box(), false)
	}
	t.Logf("%d of %d clicks lost", lost, clicks)
	if uintptr(windows.GetForegroundWindow()) != w.hwnd {
		t.Error("the window isn't in front at the end")
	}
}
