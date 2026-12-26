package winhud

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop"
)

// twoScreens are a primary at 100% and a second one to its right at 200%.
func twoScreens(t *testing.T) []screen {
	a, b := loopScreen(t, 96), loopScreen(t, 192)
	a.d.Out, b.d.Out = desktop.Output{Name: "a"}, desktop.Output{Name: "b"}
	b.d.Dev, b.work = pxRect{1920, 0, 5760, 2160}, pxRect{1920, 0, 5760, 2080}
	return []screen{a, b}
}

func (r *loopRig) onScreen(t *testing.T, i int, when string) {
	t.Helper()
	p, s := r.passive(), r.plat.ss[i]
	if !p.visible || p.x < s.d.Dev.x0 || p.x+p.w > s.d.Dev.x1 || r.l.painter.sc != s.d.Sc {
		t.Errorf("%s: the capsule (visible %v) is at x %d, %d wide, want monitor %d", when, p.visible, p.x, p.w, i)
	}
}

func screensRig(t *testing.T, s core.Settings) *loopRig {
	r := newLoopRig(t, core.Status{State: core.StateIdle, Settings: s, Conversation: core.Conversation{ID: "c1"}})
	r.plat.ss = twoScreens(t)
	r.l.displaysChanged()
	r.l.settle()
	return r
}

func TestTheCapsuleOpensWhereTheUserWorks(t *testing.T) {
	r := screensRig(t, core.DefaultSettings())
	r.plat.current = 1
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 1})
	r.onScreen(t, 1, "opened")

	r.plat.current = 0
	r.event(core.Event{Kind: core.EvState, State: core.StateActing, Turn: 1})
	r.l.displaysChanged()
	r.l.settle()
	r.onScreen(t, 1, "open while the user goes elsewhere")

	r.event(core.Event{Kind: core.EvError, Text: "Something broke", Turn: 1}, core.Event{Kind: core.EvState, State: core.StateError, Turn: 1})
	r.click(r.button(t, ActionClose))
	if r.passive().visible {
		t.Fatal("the capsule did not close")
	}
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 2})
	r.onScreen(t, 0, "opened again")

	// Its monitor goes, and then the platform can't tell which is in use.
	r.plat.ss, r.plat.current = r.plat.ss[1:], -1
	r.l.displaysChanged()
	r.l.settle()
	r.onScreen(t, 0, "on the monitor left")
	r.noFailures(t)
}

// The idle marker can have been up for hours when a turn starts elsewhere.
func TestATurnTakesTheYoloMarkerAlong(t *testing.T) {
	s := core.DefaultSettings()
	s.Approvals = core.ApproveYolo
	r := screensRig(t, s)
	r.onScreen(t, 0, "the marker")
	r.plat.current = 1
	r.l.placeDirty = true
	r.l.settle()
	r.onScreen(t, 0, "the marker stays")
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 1})
	r.onScreen(t, 1, "the turn")
	r.noFailures(t)
}

func TestTheTaskbarIsNoWork(t *testing.T) {
	for name, want := range map[string]bool{"Shell_TrayWnd": true, "Shell_SecondaryTrayWnd": true, "Progman": true, "WorkerW": true, "Notepad": false, "": false} {
		if isShellClass(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}
