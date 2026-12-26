package winhud

import (
	"errors"
	"log/slog"
	"time"

	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/takeover"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
)

// Two system-wide shortcuts answer a question from the keyboard, which the HUD never has. Each is a
// press of the button it stands for and needs all a click needs: the button on screen, so every page
// of a long question seen, for the question the controller waits on. On top of that:
//
//   - They are registered only while their button is on screen, and given back for every guard.
//   - A press in the first moments of a question counts for neither: it was meant for something else.
//   - The system says that the keys were pressed, not by whom. So a press only counts when the
//     takeover watcher saw the user's own hand make it. While it doesn't watch there are no shortcuts.

type answerKey uint8

const (
	answerDeny answerKey = iota
	answerAllow
	answerKeys
)

// answerBinding is a shortcut and what it does.
type answerBinding struct {
	chord  shortcut.Chord
	action Action
}

var answerBindings = [answerKeys]answerBinding{
	answerDeny:  {shortcut.Must(shortcut.Deny), ActionDeny},
	answerAllow: {shortcut.Must(shortcut.Allow), ActionAllow},
}

// answerKeyOps registers the shortcuts to one window, on the UI thread.
type answerKeyOps interface {
	registerAnswerKey(k answerKey) error
	// unregisterAnswerKey gives the shortcut back; one that is not registered is no error.
	unregisterAnswerKey(k answerKey) error
}

// handWatch tells when the user's own hand pressed a shortcut; takeover.Presses in production.
type handWatch interface {
	Last(k int) time.Time
	// Ready is nil while presses are being watched.
	Ready() error
	Stop()
}

// watchHands watches the shortcuts as sys numbers their keys. wake runs after a press, on another
// thread.
func watchHands(sys shortcut.System, wake func()) handWatch {
	var chords []takeover.Chord
	for _, b := range answerBindings {
		code, ok := b.chord.Code(sys)
		if !ok {
			return nil
		}
		c := b.chord
		chords = append(chords, takeover.Chord{Key: code, Ctrl: c.Ctrl, Alt: c.Alt, Shift: c.Shift, Super: c.Super})
	}
	p, err := takeover.WatchPresses(wake, chords...)
	if err != nil {
		slog.Warn("winhud: no shortcuts to answer a question", "err", err)
		return nil
	}
	return p
}

const (
	// answerDelay is how long a question, or an Allow that comes with its last page, is on screen
	// before the keyboard can answer it.
	answerDelay = hudmodel.AllowDelay
	// handSlack is how far apart the system and the watcher may tell of one press. On macOS they are
	// two threads.
	handSlack = 500 * time.Millisecond
)

// shownText is what an answer is for, to the letter.
type shownText struct{ id, title, detail, how, note, risk string }

func textOf(f *Frame) shownText {
	if f.Empty() || !f.Scene.HasApproval {
		return shownText{}
	}
	a := f.Scene.Approval
	return shownText{a.ID, a.Title, a.Detail, a.How, a.Note, a.Risk}
}

// answerPress is a press waiting for settle, bound to what was on screen when it came.
type answerPress struct {
	k    answerKey
	t    Target
	q    shownText
	at   time.Time
	gen  uint64
	conv string
	turn int
	ok   bool
}

// answerInput is the loop's side of the shortcuts, on the UI thread.
type answerInput struct {
	keys  answerKeyOps // nil when the window has none
	hand  handWatch    // nil when nothing can tell the user's presses
	held  [answerKeys]bool
	tried [answerKeys]bool // for this question: one another app has is not asked for again
	since [answerKeys]time.Time
	used  [answerKeys]time.Time // the last press by hand that was looked at
	q     shownText
	press answerPress
	stuck bool // a failed release was logged

	sys     shortcut.System
	names   [answerKeys]string // the shortcuts as the buttons spell them
	refused [answerKeys]bool   // for this question
}

// watch has hand tell the user's presses of the shortcuts, which sys spells its own way.
func (a *answerInput) watch(sys shortcut.System, hand handWatch) {
	a.hand, a.sys = hand, sys
	for k, b := range answerBindings {
		a.names[k] = b.chord.Short(sys)
	}
}

// startAnswers connects the shortcuts to the capsule's window. The hand is set before start.
func (l *hudLoop) startAnswers() { l.answers.keys, _ = l.passive.ops.(answerKeyOps) }

// answerButton is the button on screen that k presses.
func (l *hudLoop) answerButton(k answerKey) (Target, bool) {
	f := l.frame
	if f.Empty() || !f.Scene.HasApproval || !f.Answerable(f.Scene.Approval.ID) || !l.ov.inputAllowed() || !l.ov.onScreen(l.passive.ref) {
		return Target{}, false
	}
	for _, tg := range l.targets {
		if tg.inUse && tg.t.Action == answerBindings[k].action && tg.t.ApprovalID == f.Scene.Approval.ID {
			return tg.t, l.ov.onScreen(tg.ref)
		}
	}
	return Target{}, false
}

// answerKeyInput records a press. It runs inside the window procedure, after the guards were checked;
// settle acts on it.
func (l *hudLoop) answerKeyInput(k answerKey, at uint32) {
	a := &l.answers
	now := l.plat.inputClock()
	when := stampTime(now, at)
	if k >= answerKeys || !a.held[k] || when <= l.inputSince {
		return
	}
	t, ok := l.answerButton(k)
	if !ok {
		return
	}
	v := l.model.View()
	a.press = answerPress{
		k: k, t: t, q: textOf(l.frame), at: l.now().Add(-time.Duration(now-when) * time.Millisecond),
		gen: l.ov.inputGeneration(), conv: v.Conversation, turn: v.Turn, ok: true,
	}
}

// byHand reports that the watcher saw the user make press p, and whether it may still come to.
func (l *hudLoop) byHand(p answerPress) (seen, wait bool) {
	a := &l.answers
	if a.hand == nil || a.hand.Ready() != nil {
		return false, false
	}
	hand := a.hand.Last(int(p.k))
	if hand.After(a.used[p.k]) && hand.Sub(p.at).Abs() <= handSlack {
		a.used[p.k] = hand
		return !hand.Before(a.since[p.k].Add(answerDelay)), false
	}
	return false, l.now().Sub(p.at) <= handSlack
}

// runAnswerKey acts on the recorded press if what it was meant for is still on screen. The watcher
// may tell of it later than the system did; its wake comes back here.
func (l *hudLoop) runAnswerKey() {
	a := &l.answers
	p := a.press
	if !p.ok {
		return
	}
	a.press = answerPress{}
	if l.ov.inputGeneration() != p.gen || !a.held[p.k] || textOf(l.frame) != p.q {
		return
	}
	if t, ok := l.answerButton(p.k); !ok || t != p.t {
		return
	}
	st := l.ctl.Status()
	if v := l.model.View(); v.Conversation != p.conv || v.Turn != p.turn || st.Conversation.ID != p.conv {
		return
	}
	seen, wait := l.byHand(p)
	if wait {
		a.press = p
	}
	if seen && l.answer(p.t, st) {
		l.dirty = true
	}
}

// syncAnswers holds each shortcut exactly while its button is on screen.
func (l *hudLoop) syncAnswers() {
	a := &l.answers
	if a.keys == nil || a.hand == nil {
		return
	}
	if q := textOf(l.frame); q != a.q {
		a.q, a.press, a.tried, a.refused = q, answerPress{}, [answerKeys]bool{}, [answerKeys]bool{}
		for k := range a.since {
			a.since[k] = l.now()
		}
	}
	watching := a.hand.Ready() == nil
	for k := range answerKeys {
		if _, ok := l.answerButton(k); !ok || !watching {
			l.dropAnswerKey(k)
			continue
		}
		if a.held[k] || a.tried[k] {
			continue
		}
		a.tried[k] = true
		a.refused[k] = false
		if err := a.keys.registerAnswerKey(k); err != nil {
			slog.Warn("winhud: shortcut unavailable, use the button", "keys", answerBindings[k].chord.String(), "err", err)
			a.refused[k] = true
			continue
		}
		a.held[k], a.since[k] = true, l.now()
	}
}

// syncHints has the buttons name the shortcuts that work, and reports a change to draw. A guard takes
// them away only for a moment, so the names stay.
func (l *hudLoop) syncHints() bool {
	a := &l.answers
	if l.painter == nil {
		return false
	}
	h := answerHints{names: a.names, off: a.refused}
	if a.keys == nil || a.hand == nil {
		h = answerHints{}
	} else if a.hand.Ready() != nil {
		h.off = [answerKeys]bool{true, true}
	}
	if h == l.painter.hints {
		return false
	}
	l.painter.hints, l.dirty = h, true
	return true
}

// releaseAnswerKey gives a shortcut back. One the system would not release stays recorded, so the
// next call tries again.
func (l *hudLoop) releaseAnswerKey(k answerKey) error {
	a := &l.answers
	a.tried[k] = false
	if a.press.k == k {
		a.press = answerPress{}
	}
	if !a.held[k] {
		return nil
	}
	if err := a.keys.unregisterAnswerKey(k); err != nil {
		return err
	}
	a.held[k], a.stuck = false, false
	return nil
}

// releaseAnswerKeys gives both back; a guard refuses to run until it succeeds.
func (l *hudLoop) releaseAnswerKeys() error {
	return errors.Join(l.releaseAnswerKey(answerDeny), l.releaseAnswerKey(answerAllow))
}

// dropAnswerKey releases a shortcut where a failure must not stop the HUD: without its button a
// press does nothing, and every later settle tries again.
func (l *hudLoop) dropAnswerKey(k answerKey) {
	if err := l.releaseAnswerKey(k); err != nil && !l.answers.stuck {
		l.answers.stuck = true
		slog.Warn("winhud: release a shortcut", "keys", answerBindings[k].chord.String(), "err", err)
	}
}

func (l *hudLoop) dropAnswerKeys() {
	l.dropAnswerKey(answerDeny)
	l.dropAnswerKey(answerAllow)
}

// closeAnswers releases the shortcuts for good, before their window goes.
func (l *hudLoop) closeAnswers() error {
	err := l.releaseAnswerKeys()
	if l.answers.hand != nil {
		l.answers.hand.Stop()
	}
	l.answers = answerInput{}
	return err
}
