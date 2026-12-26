package winhud

import (
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/takeover"
)

// Esc closes a full screen also when another window has the keyboard, which a system can give to one
// the user can't even see. The takeover watcher tells of the user's own Esc wherever it goes, so a
// press counts when the full screen is what they look at. The press isn't taken from the window that
// has the keyboard. While takeover detection is off, Esc needs the keyboard, and the view's close
// button remains.
//
// On Linux there is nothing to do: the compositor gives a full screen the keyboard for as long as it
// asks for it.

// keyboardAt says who has the keyboard, as seen from a full screen that should have it.
type keyboardAt uint8

const (
	keysElsewhere keyboardAt = iota // a window the user can see, on another monitor or above
	keysOurs
	keysUnseen // no window, or one the full screen covers
)

// escWait is how long a press waits for what it depends on: the end of a guard, or the word that
// fazai stopped, which reaches the UI thread a moment after it happened.
const escWait = time.Second

// watchEsc tells when the user's own hand presses Esc alone. notify runs on another thread.
func watchEsc(sys shortcut.System, notify func()) handWatch {
	key := uint32(0x1B) // VK_ESCAPE
	if sys == shortcut.Mac {
		key = 0x35 // kVK_Escape
	}
	p, err := takeover.WatchPresses(notify, takeover.Chord{Key: key})
	if err != nil {
		slog.Warn("winhud: Esc closes a full screen only when it has the keyboard", "err", err)
		return nil
	}
	return p
}

// escPress is one Esc of the user's.
type escPress struct {
	at    time.Time
	keys  keyboardAt
	known bool // keys is from the moment of the press
}

// escWatch takes the presses from the watcher's thread to the UI thread.
type escWatch struct {
	top  atomic.Uintptr // the full screen Esc is for, 0 with none
	seen func(top uintptr) (at keyboardAt, known bool)
	wake func()

	mu   sync.Mutex
	hand handWatch
	got  []escPress

	// UI thread. One press can arrive twice, from the watcher and as a key of a window's.
	waiting  []escPress
	last     time.Time // the press from the watcher looked at last
	closed   bool      // it closed a view
	answered bool      // its key came to a window too
	early    time.Time // an Esc that came to a window before the watcher told of it
}

func (e *escWatch) start(watch func(notify func()) handWatch) {
	hand := watch(e.pressed)
	e.mu.Lock()
	e.hand = hand
	e.mu.Unlock()
}

func (e *escWatch) stop() {
	e.mu.Lock()
	hand := e.hand
	e.hand, e.got = nil, nil
	e.mu.Unlock()
	if hand != nil {
		hand.Stop()
	}
}

// pressed runs on the watcher's thread, before the press reaches any window: one above the full
// screen may close with it, and then the full screen would look like the one in front.
func (e *escWatch) pressed() {
	top := e.top.Load()
	if top == 0 {
		return
	}
	at, known := e.seen(top)
	e.mu.Lock()
	if e.hand != nil && len(e.got) < 16 {
		e.got = append(e.got, escPress{e.hand.Last(0), at, known})
	}
	e.mu.Unlock()
	e.wake()
}

func (e *escWatch) take() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.waiting, e.got = append(e.waiting, e.got...), nil
}

func samePress(a, b time.Time) bool { return !a.IsZero() && a.Sub(b).Abs() <= handSlack }

// byKey takes an Esc that came to a window, and reports whether it still has something to do.
func (e *escWatch) byKey(at time.Time) bool {
	if i := slices.IndexFunc(e.waiting, func(p escPress) bool { return samePress(p.at, at) }); i >= 0 {
		e.last, e.closed, e.answered = e.waiting[i].at, true, true
		e.waiting = slices.Delete(e.waiting, i, i+1)
		return true
	}
	if samePress(e.last, at) && !e.answered {
		e.answered = true
		return !e.closed
	}
	e.early = at
	return true
}

// byHand takes a press from the watcher, and reports whether it still has something to do.
func (e *escWatch) byHand(p escPress) bool {
	e.last, e.closed, e.answered = p.at, false, false
	if samePress(e.early, p.at) {
		e.early, e.closed, e.answered = time.Time{}, true, true
		return false
	}
	return true
}

// turned follows the turn. A press before its end was for fazai, even if it is why it ended.
func (st *nativeStage) turned(ev core.Event) {
	busy := busyState(st.state())
	if st.busy && !busy {
		if st.idle = ev.At; ev.At.IsZero() {
			st.idle = st.now()
		}
	}
	st.busy = busy
}

func (st *nativeStage) topFull() *nativeView {
	for _, n := range slices.Backward(st.open) {
		if n.view.Mode == core.ViewFullscreen {
			return n
		}
	}
	return nil
}

// runEsc closes the full screen for a press the watcher told of.
func (st *nativeStage) runEsc(now time.Time) {
	st.esc.take()
	waiting := st.esc.waiting
	st.esc.waiting = nil
	for _, p := range waiting {
		n := st.topFull()
		switch {
		case n == nil || p.at.Before(n.born) || p.at.Before(st.idle) || now.Sub(p.at) > escWait:
			st.esc.byHand(p)
			continue
		case st.away || !st.ov.inputAllowed():
			st.esc.waiting = append(st.esc.waiting, p)
			continue
		}
		if !st.esc.byHand(p) {
			continue
		}
		if !p.known {
			p.keys = st.keyboardFrom(n)
		}
		if p.keys != keysElsewhere {
			st.esc.closed = true
			st.closedByUser(n)
		}
	}
}

// keyboardFrom is who has the keyboard now, as seen from n.
func (st *nativeStage) keyboardFrom(n *nativeView) keyboardAt {
	at := n.win.keyboard()
	if at != keysUnseen {
		return at
	}
	ss, err := st.screens()
	if err != nil {
		return keysElsewhere
	}
	if i := st.plat.inUse(ss); i >= 0 && i < len(ss) && ss[i].d.Dev != n.scr.d.Dev {
		return keysElsewhere
	}
	return at
}
