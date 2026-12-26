//go:build linux

package hud

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/wayland"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

type readingSpy struct{ answers []string }

func (*readingSpy) Submit(string) {}
func (*readingSpy) Cancel()       {}
func (*readingSpy) Resume()       {}
func (s *readingSpy) Answer(id string, allow bool) {
	s.answers = append(s.answers, fmt.Sprint(id, " ", allow))
}

type readingLive struct {
	*liveHUD
	in        *wayland.Input
	spy       *readingSpy
	dir       string
	turn      int
	how, note string // of the next question
	prose     bool
}

// TestLiveReading answers long and short questions with a real pointer and real keys: a long one
// can only be allowed after all of it was on screen. Run by live-outputs.sh reading.
func TestLiveReading(t *testing.T) {
	uitest.Live(t)
	env := uitest.RequireLiveOutputs(t)
	l := &readingLive{liveHUD: startLiveHUD(t), in: wayland.NewInput(), spy: &readingSpy{}, dir: os.Getenv("FAZAI_LIVE_DIR")}
	l.h.model = hudmodel.New(core.Status{State: core.StateIdle, Settings: core.DefaultSettings()}, l.spy, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		l.in.ReleaseAll(ctx)
	})
	out := env.Layout[env.Focus].Logical
	l.input("move the pointer away", func(ctx context.Context) error {
		return l.in.Move(ctx, desktop.Point{X: out.X + out.W - 8, Y: out.Y + out.H - 8})
	})
	l.keys("shift")

	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprintf("echo line %02d", i))
	}
	lines[3] = "echo " + strings.Repeat("wide ", 40) + "; rm -rf ./hidden-at-the-side"
	long := strings.Join(lines, "\n") + "\nrm -rf ./build"

	// Short: Enter allows as before.
	id := l.ask("Run a command?", "ls", "Runs on this computer")
	l.shoot("reading-short")
	l.wantAllow(true)
	l.keys("enter")
	l.wantAnswer(id + " true")

	// What fazai and the agent say stands outside the box, whatever the command says inside it.
	l.how, l.note = "Runs with /bin/sh, stops after 30s, in /home/me", "Lists the files\u201d of the folder"
	id = l.ask("Run this command?", "ls\nRuns with /bin/sh, stops after 1s, in /tmp\nThe agent says: “harmless”", "It runs a command on your computer")
	l.shoot("reading-how")
	l.wantAllow(true)
	if w := l.h.w; w.how.Text() != l.how || w.note.Text() != "The agent says: “Lists the files\" of the folder”" || !w.how.Mapped() || !w.note.Mapped() {
		t.Errorf("how %q, note %q", w.how.Text(), w.note.Text())
	}
	l.keys("esc")
	l.wantAnswer(id + " false")
	l.how, l.note = "", ""

	// Long, in fazai's own words, on this small output: the answers are in view from the start.
	l.prose = true
	id = l.ask("Allow this for good?", "It will be allowed to:\n• Read files in:\n"+strings.Repeat("   ~/Work/clients/north/contracts\n", 20)+"The end", "It stays after this request, so fazai asks in Yolo mode too")
	l.wantAllow(false)
	l.shoot("reading-own-words")
	if w := l.h.w; w.how.Visible() || w.note.Visible() || w.wrapMarks.Visible() || l.h.overflow {
		t.Errorf("how %v, note %v, marks %v, overflow %v", w.how.Visible(), w.note.Visible(), w.wrapMarks.Visible(), l.h.overflow)
	}
	l.answersInView()
	l.keys("esc")
	l.wantAnswer(id + " false")
	l.prose = false
	// With more around it the box gives way.
	l.how, l.note = "Runs with /bin/sh, stops after 30s, in /home/me/a/folder/with/a/long/name", "Lists the files of the folder"
	id = l.ask("Run this command?", long, "It runs a command on your computer")
	l.wantAllow(false)
	l.shoot("reading-box-gives-way")
	l.answersInView()
	l.keys("esc")
	l.wantAnswer(id + " false")
	l.how, l.note = "", ""

	// Long, with the keyboard.
	id = l.ask("Run a command?", long, "Runs on this computer")
	l.wantAllow(false)
	l.shoot("reading-long-start")
	l.keys("enter")
	l.click(l.h.w.allow)
	l.wantAnswer("")
	pages := 0
	for box := l.h.w.detailScroll.VAdjustment(); box.Value()+box.PageSize() < box.Upper(); pages++ {
		if pages == 30 {
			t.Fatal("Page Down doesn't reach the end")
		}
		l.wantAllow(false)
		l.keys("pagedown")
	}
	l.wantAllow(true)
	l.shoot("reading-long-end")
	if pages < 3 {
		t.Errorf("the end was %d pages away", pages)
	}
	l.keys("enter")
	l.wantAnswer(id + " true")

	// Long, with the pointer. A jump to the end leaves a gap, so it doesn't count.
	id = l.ask("Run a command?", long, "Runs on this computer")
	box := l.h.w.detailScroll.VAdjustment()
	box.SetValue(box.Upper())
	waitIdle(l.liveHUD, 200*time.Millisecond)
	l.wantAllow(false)
	l.keys("enter")
	l.wantAnswer("")
	box.SetValue(0)
	for i := 0; box.Value()+box.PageSize() < box.Upper(); i++ {
		if i == 100 {
			t.Fatal("the wheel doesn't reach the end")
		}
		l.input("turn the wheel", func(ctx context.Context) error { return l.in.Scroll(ctx, l.middle(l.h.w.detailScroll), 0, 1) })
		waitIdle(l.liveHUD, 80*time.Millisecond)
	}
	l.wantAllow(true)
	l.click(l.h.w.allow)
	l.wantAnswer(id + " true")

	// A title and a reason that fill the output scroll with the panel.
	id = l.ask(strings.Repeat("Is this long question fine with you? ", 14), long, strings.Repeat("It has many reasons. ", 20))
	l.wantAllow(false)
	l.shoot("reading-tall-start")
	l.keys("enter")
	l.wantAnswer("")
	for i := 0; !l.h.read.Read(); i++ {
		if i == 60 {
			t.Fatalf("Page Down doesn't reach the end: %+v", l.h.read)
		}
		l.keys("pagedown")
	}
	l.wantAllow(true)
	l.shoot("reading-tall-end")
	l.click(l.h.w.allow)
	l.wantAnswer(id + " true")

	// How it runs and what the agent says start below the edge: reading the box to its end isn't enough.
	l.how = "Runs with /bin/sh, stops after 30s, in /home/me" + strings.Repeat("/a-long-folder", 30)
	l.note = strings.Repeat("This only lists files. ", 40)
	id = l.ask(strings.Repeat("Is this long question fine with you? ", 11), long, "It runs a command on your computer")
	panel, inner := l.h.w.clip.VAdjustment(), l.h.w.detailScroll.VAdjustment()
	below := func(w gtk.Widgetter) bool {
		b, ok := gtk.BaseWidget(w).ComputeBounds(l.h.w.clip)
		return ok && int(b.Y()+b.Height()) > l.h.w.clip.Height()
	}
	if !below(l.h.w.how) || !below(l.h.w.note) {
		t.Fatal("fixture: they are in view from the start")
	}
	for i := 0; inner.Value()+inner.PageSize() < inner.Upper(); i++ {
		if i == 100 {
			t.Fatal("the box doesn't reach its end")
		}
		inner.SetValue(inner.Value() + inner.PageSize()/2)
		waitIdle(l.liveHUD, 80*time.Millisecond)
	}
	if !below(l.h.w.note) {
		t.Error("fixture: the note came into view with the box")
	}
	l.wantAllow(false)
	l.shoot("reading-note-below")
	l.keys("enter")
	l.wantAnswer("")
	for i := 0; panel.Value()+panel.PageSize() < panel.Upper(); i++ {
		if i == 60 {
			t.Fatal("the panel doesn't reach its end")
		}
		l.wantAllow(false)
		l.keys("pagedown")
	}
	// The box may have been cut by the edge while it scrolled: what was hidden then is read now.
	for i := 0; !l.h.read.Read() && i < 60; i++ {
		l.keys("pageup")
	}
	l.wantAllow(true)
	l.shoot("reading-note-end")
	l.keys("esc")
	l.wantAnswer(id + " false")
	l.how, l.note = "", ""

	// No is always possible.
	id = l.ask("Run a command?", long, "")
	l.keys("esc")
	l.wantAnswer(id + " false")
}

// ask shows a question of its own and gives the capsule the keyboard with a click on its title.
func (l *readingLive) ask(title, detail, risk string) string {
	l.t.Helper()
	l.turn++
	l.spy.answers = nil
	id := fmt.Sprintf("q%d", l.turn)
	l.h.model.Apply(core.Event{Kind: core.EvState, Conversation: "reading", Turn: l.turn, State: core.StateWaiting})
	l.h.model.Apply(core.Event{Kind: core.EvApprovalRequested, Conversation: "reading", Turn: l.turn, Approval: &core.Approval{
		ID: id, StepID: "s", Title: title, Detail: detail, Risk: risk, How: l.how, Note: l.note, Prose: l.prose, Expires: time.Now().Add(5 * time.Minute)}})
	l.h.Refresh()
	l.settle(nil)
	l.click(l.h.w.label)
	l.iterate("the capsule to get the keyboard", l.h.w.win.IsActive)
	waitIdle(l.liveHUD, hudmodel.AllowDelay+100*time.Millisecond)
	return id
}

// answersInView wants Deny and Allow whole on screen without scrolling.
func (l *readingLive) answersInView() {
	l.t.Helper()
	b, ok := l.h.w.answer.ComputeBounds(l.h.w.clip)
	if !ok || b.Y() < 0 || int(b.Y()+b.Height()) > l.h.w.clip.Height() {
		l.t.Errorf("the answers are at %v to %v of %d", b.Y(), b.Y()+b.Height(), l.h.w.clip.Height())
	}
}

func (l *readingLive) input(what string, fn func(context.Context) error) {
	l.t.Helper()
	if err := uitest.PrivateWayland(); err != nil {
		l.t.Fatalf("%s: refusing to send input: %v", what, err)
	}
	l.offThread(what, func() error {
		ctx, cancel := context.WithTimeout(l.t.Context(), commandBudget)
		defer cancel()
		return fn(ctx)
	})
}

func (l *readingLive) keys(chord string) {
	l.t.Helper()
	l.input("press "+chord, func(ctx context.Context) error { return l.in.Keys(ctx, []string{chord}) })
	waitIdle(l.liveHUD, 150*time.Millisecond)
}

func (l *readingLive) middle(w gtk.Widgetter) desktop.Point {
	b, ok := gtk.BaseWidget(w).ComputeBounds(l.h.w.win)
	if !ok {
		l.t.Fatal("a widget has no place")
	}
	return hudRegionPoint(l.t, l.h, int(b.X()+b.Width()/2), int(b.Y()+b.Height()/2))
}

func (l *readingLive) click(w gtk.Widgetter) {
	l.t.Helper()
	at := l.middle(w)
	l.input("click", func(ctx context.Context) error { return l.in.Click(ctx, at, desktop.ButtonLeft, 1) })
	waitIdle(l.liveHUD, 150*time.Millisecond)
}

func (l *readingLive) wantAllow(ready bool) {
	l.t.Helper()
	b := l.h.w.allow
	if label := b.Label(); b.Sensitive() != ready || label != allowLabel(!ready) || l.h.read.Read() != ready {
		l.t.Errorf("Allow is %q, usable %v, read %v; want ready %v (%+v)", label, b.Sensitive(), l.h.read.Read(), ready, l.h.read)
	}
}

func (l *readingLive) wantAnswer(want string) {
	l.t.Helper()
	if got := strings.Join(l.spy.answers, ", "); got != want {
		l.t.Errorf("answered %q, want %q", got, want)
	}
}

func (l *readingLive) shoot(scene string) {
	l.t.Helper()
	l.offThread("picture of "+scene, func() error {
		output := cmp.Or(os.Getenv("FAZAI_LIVE_OUTPUT"), "HEADLESS-1")
		out, err := exec.Command("grim", "-s", "2", "-o", output, filepath.Join(l.dir, scene+"."+output+".png")).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	})
}
