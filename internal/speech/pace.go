package speech

import "time"

const (
	stepDelay  = 250 * time.Millisecond // a newer step within this replaces the last one unheard
	stepFresh  = 700 * time.Millisecond // how long after its end a step is still worth saying
	repeatWait = 10 * time.Second       // the same words aren't said again within this
)

// pace decides which line is said next: one plays, one waits, and a newer line takes the waiting
// one's place, so speech never falls behind the screen. It is pure: the caller says what time it
// is and does the speaking.
type pace struct {
	playing bool
	waiting *waiting
	said    map[string]time.Time // when each recent line was started
}

type waiting struct {
	line
	due   time.Time // when it may start
	ended time.Time // when its step ended; zero while it runs
	again bool      // it was started before and failed: not a repeat
}

// offer proposes a line. cut says that what is playing must be stopped for it.
func (p *pace) offer(now time.Time, l line) (cut bool) {
	w := &waiting{line: l, due: now}
	switch l.kind {
	case kindNone:
		return false
	case kindUrgent:
		p.waiting = w
		return p.playing
	case kindLook:
		if p.waiting != nil {
			return false // anything else says more
		}
	}
	if p.waiting != nil && p.waiting.kind == kindUrgent {
		return false
	}
	if l.kind != kindReply {
		w.due = now.Add(stepDelay)
	}
	p.waiting = w
	return false
}

// ended says that the step with this id is over.
func (p *pace) ended(now time.Time, id string) {
	if w := p.waiting; w != nil && w.id == id && w.ended.IsZero() {
		w.ended = now
	}
}

// answered drops the question with this id when it wasn't asked aloud yet.
func (p *pace) answered(id string) {
	if w := p.waiting; w != nil && w.kind == kindUrgent && w.id == id {
		p.waiting = nil
	}
}

// clear drops the waiting line.
func (p *pace) clear() { p.waiting = nil }

// next returns the line to start now, which then counts as playing until finished is called.
// Without one, wait is how long until the waiting line is due, or 0 when nothing waits for time.
func (p *pace) next(now time.Time) (l line, ok bool, wait time.Duration) {
	w := p.waiting
	if p.playing || w == nil {
		return line{}, false, 0
	}
	if d := w.due.Sub(now); d > 0 {
		return line{}, false, d
	}
	p.waiting = nil
	for text, at := range p.said {
		if now.Sub(at) >= repeatWait {
			delete(p.said, text)
		}
	}
	if w.kind == kindStep || w.kind == kindLook {
		if !w.ended.IsZero() && now.Sub(w.ended) >= stepFresh {
			return line{}, false, 0
		}
		if _, repeated := p.said[w.text]; repeated && !w.again {
			return line{}, false, 0
		}
	}
	if p.said == nil {
		p.said = map[string]time.Time{}
	}
	p.said[w.text] = now
	p.playing = true
	return w.line, true, 0
}

// finished says that the playing line ended or was stopped.
func (p *pace) finished() { p.playing = false }

// retry puts a line that failed back, unless something newer waits.
func (p *pace) retry(now time.Time, l line) {
	if p.waiting == nil {
		p.waiting = &waiting{line: l, due: now, again: true}
	}
}
