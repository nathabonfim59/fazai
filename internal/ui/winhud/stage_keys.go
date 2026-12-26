package winhud

import "time"

// settleKeys is how long after the keyboard changed hands it is seen to that it stays there. Windows
// settle for a moment after fazai worked in them, and one that finishes something late can come to
// the front without the user having asked for it; Wine can undo a change made right after another.
const settleKeys = time.Second

// lookSoon is how often to look meanwhile.
const lookSoon = 50 * time.Millisecond

// keyboardAt says who has the keyboard, as seen from a full screen that should have it.
type keyboardAt uint8

const (
	keysElsewhere keyboardAt = iota // a window the user can see, on another monitor or above
	keysOurs
	keysUnseen // no window, or one the full screen covers
)

// fullKeys keeps a full screen's keyboard, for a system where taking it can fail or not last. Esc
// closes a full screen whenever the user can't mean another window with it: one that has the
// keyboard underneath, out of sight, isn't what they look at.
type fullKeys struct{ since time.Time }

// begin is the full screen taking the keyboard, when it is opened or after a turn, or giving it up.
func (k *fullKeys) begin(now time.Time) { k.since = now }

func (k *fullKeys) settling(now time.Time) bool { return now.Sub(k.since) < settleKeys }

// next says whether to take the keyboard again, whether Esc has to be asked for without it, and
// when to look again, 0 for not until something changes.
func (k *fullKeys) next(now time.Time, at keyboardAt) (take, esc bool, wait time.Duration) {
	soon := k.settling(now)
	switch {
	case at == keysOurs && !soon:
		return false, false, 0
	case at == keysUnseen:
		take, esc = soon, true
	}
	if soon {
		return take, esc, lookSoon
	}
	return take, esc, 250 * time.Millisecond
}
