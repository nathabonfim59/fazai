package winhud

import "log/slog"

// replyPoint is where the mouse was on the capsule, in its logical pixels.
type replyPoint struct {
	x, y int
	ok   bool
}

// replyInput is what the mouse did to the reply, recorded by the window procedures and acted on
// in settle like a click. All of it was meant for the frame on screen then, which is still the
// one the reader last laid out.
type replyInput struct {
	gen   uint64
	conv  string
	turn  int
	begin replyPoint // the button went down here
	to    replyPoint // and moved here
	lines int        // to scroll down
	ok    bool

	wheel int // travel short of a line, in wheelNotch/wheelLines
	bar   bool
	grab  int // where the thumb is held, from its top
}

// readsReply reports whether the wheel over a's window scrolls the reply.
func readsReply(a Action) bool { return a == ActionReply || a == ActionExpand || a == ActionCopy }

// recordReply returns the input to add to, void of what was meant for anything else.
func (l *hudLoop) recordReply() *replyInput {
	p, v, gen := &l.reply, l.model.View(), l.ov.inputGeneration()
	if !p.ok || p.gen != gen || p.conv != v.Conversation || p.turn != v.Turn {
		p.begin, p.to, p.lines = replyPoint{}, replyPoint{}, 0
	}
	p.gen, p.conv, p.turn, p.ok = gen, v.Conversation, v.Turn, true
	return p
}

// replyWheel records a wheel step of delta over tg, which is away from the user when positive.
func (l *hudLoop) replyWheel(tg *target, delta int, at uint32) {
	if l.closed || l.inside {
		return
	}
	l.inside = true
	defer func() { l.inside = false }()
	l.checkGuard()
	if when := stampTime(l.plat.inputClock(), at); when <= l.inputSince || when <= tg.since || !tg.inUse || !l.ov.inputAllowed() {
		return
	}
	p := l.recordReply()
	if (delta > 0) != (p.wheel > 0) {
		p.wheel = 0 // turned back
	}
	p.wheel += delta * wheelLines
	p.lines -= p.wheel / wheelNotch
	p.wheel %= wheelNotch
}

// replyDrag records where a press on the reply is now. The pointer may be outside the window.
func (l *hudLoop) replyDrag(tg *target, x, y int, begin bool) {
	pt := replyPoint{l.sc.logical(tg.at.x0 + x), l.sc.logical(tg.at.y0 + y), true}
	p := l.recordReply()
	if begin {
		p.begin, p.to = pt, replyPoint{}
	} else {
		p.to = pt
	}
}

// runReply scrolls and selects as recorded, if the reply it was meant for is still on screen.
func (l *hudLoop) runReply() {
	if l.painter == nil {
		return
	}
	p, r, m := &l.reply, &l.painter.comp.reply, l.painter.comp.m
	begin, to, lines, ok := p.begin, p.to, p.lines, p.ok
	p.begin, p.to, p.lines, p.ok = replyPoint{}, replyPoint{}, 0, false
	v := l.model.View()
	changed := false
	if ok && l.frame != nil && l.frame == l.painter.current() && !l.frame.Reply.Empty() &&
		l.ov.inputAllowed() && l.ov.inputGeneration() == p.gen && v.Conversation == p.conv && v.Turn == p.turn {
		if begin.ok {
			if p.bar = r.onBar(begin.x); p.bar {
				if p.grab = begin.y - r.thumb.Y; p.grab < 0 || p.grab >= r.thumb.H {
					p.grab = r.thumb.H / 2
				}
				changed = r.toBar(begin.y-p.grab, m)
			} else {
				changed = r.point(begin.x, begin.y, true, m)
			}
		}
		if lines != 0 {
			changed = r.scroll(lines, m) || changed
		}
		switch {
		case !to.ok:
		case p.bar:
			changed = r.toBar(to.y-p.grab, m) || changed
		case r.dragging:
			// Dragging past an end brings the next line.
			if to.y < r.card.Y {
				changed = r.scroll(-1, m) || changed
			} else if to.y >= r.card.Y+r.card.H {
				changed = r.scroll(1, m) || changed
			}
			changed = r.point(to.x, to.y, false, m) || changed
		}
	}
	if r.dragging && (!l.press.ok || l.press.t.Action != ActionReply) {
		r.dragging, changed = false, true // let go: Copy may show now
	}
	if changed {
		l.painter.comp.stale, l.dirty = true, true
	}
}

// copyReply copies what is selected, or the whole reply, and shows on the button how it went.
func (l *hudLoop) copyReply() {
	p := l.painter
	if p == nil {
		return
	}
	text, v := p.comp.reply.copyText(), l.model.View()
	if text == "" {
		return
	}
	l.plat.copyText(text, func(err error) {
		if err != nil {
			slog.Warn("winhud: copy the reply", "err", err)
		}
		// A new display has a new painter, and another turn another reply.
		now := l.model.View()
		if l.closed || l.painter != p || now.Conversation != v.Conversation || now.Turn != v.Turn || p.comp.reply.copyText() != text {
			return
		}
		p.comp.reply.copied = copyDone
		if err != nil {
			p.comp.reply.copied = copyFailed
		}
		p.comp.stale, l.dirty = true, true
	})
}
