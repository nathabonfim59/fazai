package hudmodel

// Reading is the rule every HUD follows for a question too long to show at once: it can be allowed
// only after all of it was on screen, from its start on. What a part is, is up to the HUD: a page
// or a pixel of a scrolled box. The zero value has seen nothing. Denying never waits for it.
type Reading struct{ seen int }

// Show records that the parts from up to, but without, to were on screen. A stretch that leaves a
// gap after what was seen doesn't count: jumping to the end isn't reading.
func (r *Reading) Show(from, to int) {
	if from <= r.seen {
		r.seen = max(r.seen, to)
	}
}

// Seen is how many parts were on screen, without a gap.
func (r *Reading) Seen() int { return r.seen }

// All reports that a question of total parts was on screen whole.
func (r *Reading) All(total int) bool { return r.seen >= total }

// Restart forgets everything, for another question or another layout of this one.
func (r *Reading) Restart() { r.seen = 0 }
