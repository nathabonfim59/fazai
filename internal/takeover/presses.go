package takeover

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// A system-wide shortcut says that a chord was pressed, not by whom: another program can send the
// same keys. The watcher can tell, on Windows and macOS, so it also notes when the user's own hand
// pressed one of a few chords fazai named. It notes nothing of any other key.

// Chord is a key by the system's own number with exactly these modifiers held.
type Chord struct {
	Key                     uint32
	Ctrl, Alt, Shift, Super bool
}

// Presses is when the user last pressed each of some chords.
type Presses struct {
	chords []Chord
	notify func()

	mu sync.Mutex
	at []time.Time
}

// watchedPresses are what the running watcher fills in, each user of them with its own. The slice is
// never changed, only replaced under pressesMu: the watcher's thread reads it without waiting.
var (
	watchedPresses atomic.Pointer[[]*Presses]
	pressesMu      sync.Mutex
)

// WatchPresses notes the presses of chords until Stop, beside any others that are watched. notify
// runs after each one, on the watcher's thread, which it must not hold up.
func WatchPresses(notify func(), chords ...Chord) (*Presses, error) {
	p := &Presses{chords: slices.Clone(chords), notify: notify, at: make([]time.Time, len(chords))}
	changePresses(func(all []*Presses) []*Presses { return append(all, p) })
	return p, nil
}

// Stop ends it.
func (p *Presses) Stop() {
	changePresses(func(all []*Presses) []*Presses {
		return slices.DeleteFunc(all, func(o *Presses) bool { return o == p })
	})
}

// changePresses replaces the watched presses with what change makes of a copy.
func changePresses(change func([]*Presses) []*Presses) {
	pressesMu.Lock()
	defer pressesMu.Unlock()
	var all []*Presses
	if old := watchedPresses.Load(); old != nil {
		all = slices.Clone(*old)
	}
	all = change(all)
	watchedPresses.Store(&all)
}

// Last is when the i-th chord was last pressed, zero for never.
func (p *Presses) Last(i int) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.at[i]
}

// Ready is nil while a healthy watcher fills it in.
func (p *Presses) Ready() error { return watcherReady() }

// watcherReady is nil while the user's keys are being told from a program's.
func watcherReady() error {
	s := activeHooks.Load()
	if s == nil || !s.up.Load() {
		return errors.New("takeover: nothing is watching the keyboard")
	}
	if h := s.health(); !h.OK() {
		return errors.New(h.Fault)
	}
	return nil
}

// notePress is a key going down by the user's hand, c.Key being any key at all. Only a watched
// chord leaves a trace.
func notePress(c Chord, now time.Time) {
	all := watchedPresses.Load()
	if all == nil {
		return
	}
	for _, p := range *all {
		i := slices.Index(p.chords, c)
		if i < 0 {
			continue
		}
		p.mu.Lock()
		p.at[i] = now
		p.mu.Unlock()
		p.notify()
	}
}

// The modifiers as low-level hooks number them (winuser.h).
const (
	vkLWin     = 0x5B
	vkRWin     = 0x5C
	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLAlt     = 0xA4
	vkRAlt     = 0xA5
)

// chord is vk with the modifiers physically held. AltGr comes as a left Ctrl with the right Alt, on
// layouts that have it, so a chord with the right Alt is none at all.
func (s *hookSink) chord(vk uint32) (Chord, bool) {
	d := &s.down
	return Chord{Key: vk, Ctrl: d[vkLControl] || d[vkRControl], Alt: d[vkLAlt],
		Shift: d[vkLShift] || d[vkRShift], Super: d[vkLWin] || d[vkRWin]}, !d[vkRAlt]
}

// press follows the modifiers the user holds and gives a key going down by the user's hand. Hardware
// events have no process behind them; those any program posts, fazai too, have its id. An event's
// flags don't tell who holds a modifier, so they aren't used. Tap thread.
func (w *tapWatch) press(ev tapEvent) (Chord, bool) {
	if ev.pid != 0 || ev.tag != 0 {
		return Chord{}, false
	}
	if _, ok := macModifiers[ev.key]; ok && ev.typ == cgFlagsChanged {
		if w.held == nil {
			w.held = map[int64]bool{}
		}
		w.held[ev.key] = modifierPressed(ev.key, ev.flags)
	}
	h := w.held
	return Chord{Key: uint32(ev.key), Ctrl: h[0x3B] || h[0x3E], Alt: h[0x3A] || h[0x3D],
		Shift: h[0x38] || h[0x3C], Super: h[0x37] || h[0x36]}, ev.typ == cgKeyDown && !ev.repeat
}
