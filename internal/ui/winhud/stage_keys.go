package winhud

import "time"

// settleKeys is how long after the keyboard changed hands it is seen to that it stays there. Windows
// settle for a moment after fazai worked in them, and one that finishes something late can come to
// the front without the user having asked for it; Wine can undo a change made right after another.
const settleKeys = time.Second

// lookSoon is how often to look meanwhile.
const lookSoon = 50 * time.Millisecond

// fullKeys keeps a full screen's keyboard, for a system where taking it can fail or not last. Esc
// doesn't depend on it: see escWatch.
type fullKeys struct{ since time.Time }

// begin is the full screen taking the keyboard, when it is opened or after a turn, or giving it up.
func (k *fullKeys) begin(now time.Time) { k.since = now }

func (k *fullKeys) settling(now time.Time) bool { return now.Sub(k.since) < settleKeys }

// next says whether to take the keyboard again, and when to look again, 0 for not until something
// changes.
func (k *fullKeys) next(now time.Time, at keyboardAt) (take bool, wait time.Duration) {
	if !k.settling(now) {
		return false, 0
	}
	return at == keysUnseen, lookSoon
}
