package winhud

import (
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

// fakeEsc is the takeover watcher as the stage sees it.
type fakeEsc struct {
	at      time.Time
	notify  func()
	keys    keyboardAt
	known   bool // the platform answers from the watcher's thread
	stopped bool
}

func (e *fakeEsc) Last(int) time.Time { return e.at }
func (e *fakeEsc) Ready() error       { return nil }
func (e *fakeEsc) Stop()              { e.stopped = true }

// hand is the user pressing Esc now, with who having the keyboard. No window gets the key.
func (r *stageRig) hand(who keyboardAt) {
	r.plat.esc.at, r.plat.esc.keys = r.clock.now(), who
	r.plat.esc.notify()
}

func (r *stageRig) turnTo(s core.State) {
	r.event(core.Event{Kind: core.EvState, State: s, At: r.clock.now()})
	r.settle()
}

func escRig(t *testing.T) (*stageRig, *viewSurface) {
	t.Helper()
	r := newStageRig(t)
	r.plat.esc.known = true
	w := r.show(t, gridView(core.ViewFullscreen, 6))
	r.clock.advance(time.Second)
	return r, w
}

func TestEscWithoutTheKeyboard(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		what   string
		do     func(r *stageRig, w *viewSurface)
		closes bool
	}{
		{"a window underneath has the keyboard", func(r *stageRig, w *viewSurface) { r.hand(keysUnseen) }, true},
		{"it has the keyboard, but the key never comes", func(r *stageRig, w *viewSurface) { r.hand(keysOurs) }, true},
		{"the user is in a window they see", func(r *stageRig, w *viewSurface) { r.hand(keysElsewhere) }, false},
		{"the window above closed with the same Esc", func(r *stageRig, w *viewSurface) {
			w.who = keysUnseen
			r.hand(keysElsewhere)
		}, false},
		{"the system answers on the UI thread only", func(r *stageRig, w *viewSurface) {
			r.plat.esc.known, w.who = false, keysUnseen
			r.hand(keysElsewhere)
		}, true},
		{"the same, in a window above", func(r *stageRig, w *viewSurface) {
			r.plat.esc.known = false
			r.hand(keysUnseen)
		}, false},
		{"fazai works", func(r *stageRig, w *viewSurface) {
			r.turnTo(core.StateActing)
			r.hand(keysUnseen)
			r.settle()
			r.clock.advance(2 * time.Second)
			r.turnTo(core.StateIdle)
		}, false},
		{"fazai asks", func(r *stageRig, w *viewSurface) {
			r.turnTo(core.StateWaiting)
			r.hand(keysUnseen)
			r.settle()
			r.clock.advance(2 * time.Second)
			r.turnTo(core.StateIdle)
		}, false},
		{"this very Esc stopped fazai", func(r *stageRig, w *viewSurface) {
			r.turnTo(core.StateActing)
			r.hand(keysUnseen)
			r.clock.advance(ms)
			r.turnTo(core.StateIdle)
		}, false},
		{"fazai stopped just before, and the HUD hears of it later", func(r *stageRig, w *viewSurface) {
			r.turnTo(core.StateActing)
			stopped := r.clock.now()
			r.clock.advance(ms)
			r.hand(keysUnseen)
			r.settle()
			r.clock.advance(20 * ms)
			r.event(core.Event{Kind: core.EvState, State: core.StateDone, At: stopped})
		}, true},
		{"a guard ends right after", func(r *stageRig, w *viewSurface) {
			r.ov.allowed = false
			r.hand(keysUnseen)
			r.settle()
			if w.destroyed {
				t.Error("closed during a guard")
			}
			r.clock.advance(100 * ms)
			r.ov.allowed = true
			r.ov.gen++
		}, true},
		{"a guard ends long after", func(r *stageRig, w *viewSurface) {
			r.ov.allowed = false
			r.hand(keysUnseen)
			r.settle()
			r.clock.advance(escWait + ms)
			r.ov.allowed = true
		}, false},
		{"fazai's prompt closed with it", func(r *stageRig, w *viewSurface) {
			r.plat.prompt = true
			r.settle()
			r.hand(keysUnseen)
			r.clock.advance(ms)
			r.plat.prompt = false
		}, false},
		{"after fazai's prompt closed", func(r *stageRig, w *viewSurface) {
			r.plat.prompt = true
			r.settle()
			r.plat.prompt = false
			r.settle()
			r.clock.advance(ms)
			r.hand(keysUnseen)
		}, true},
	} {
		r, w := escRig(t)
		c.do(r, w)
		r.settle()
		if w.destroyed != c.closes {
			t.Errorf("%s: closed %t, want %t", c.what, w.destroyed, c.closes)
		}
	}
}

// One press closes one view, whichever way it is heard of first.
func TestEscClosesOneViewEach(t *testing.T) {
	two := func() (*stageRig, *viewSurface, *viewSurface) {
		r, below := escRig(t)
		v := gridView(core.ViewFullscreen, 6)
		v.Plugin = "other"
		top := r.show(t, v)
		r.clock.advance(time.Second)
		return r, below, top
	}
	r, below, top := two()
	r.hand(keysOurs)
	r.settle()
	if !top.destroyed || below.destroyed {
		t.Fatalf("the first press: top closed %t, the one below %t", top.destroyed, below.destroyed)
	}
	r.key(below, keyEscape, false) // the same press, in the window that has the keyboard now
	if below.destroyed {
		t.Fatal("one press closed both")
	}
	r.clock.advance(100 * time.Millisecond)
	r.hand(keysUnseen)
	r.settle()
	if !below.destroyed {
		t.Error("a second press right after did nothing")
	}

	r, below, top = two()
	r.key(top, keyEscape, false)
	r.hand(keysOurs)
	r.settle()
	if !top.destroyed || below.destroyed {
		t.Errorf("the key first: top closed %t, the one below %t", top.destroyed, below.destroyed)
	}
	r.clock.advance(100 * time.Millisecond)
	r.hand(keysUnseen)
	r.settle()
	if !below.destroyed {
		t.Error("a second press after the key first did nothing")
	}
}

// An Esc from before the view opened isn't for it, and no press is noted without a full screen.
func TestEscBeforeTheView(t *testing.T) {
	r := newStageRig(t)
	r.plat.esc.known = true
	r.hand(keysUnseen)
	r.clock.advance(time.Millisecond)
	first := r.show(t, gridView(core.ViewFullscreen, 6))
	pressed := r.clock.now()
	r.clock.advance(time.Millisecond)
	v := gridView(core.ViewFullscreen, 6)
	v.Plugin = "other"
	second := r.show(t, v)
	r.plat.esc.at, r.plat.esc.keys = pressed, keysUnseen
	r.plat.esc.notify()
	r.settle()
	if first.destroyed || second.destroyed {
		t.Error("an earlier Esc closed a view")
	}
	r.l.views.close()
	if !r.plat.esc.stopped {
		t.Error("Esc is still watched")
	}
}
