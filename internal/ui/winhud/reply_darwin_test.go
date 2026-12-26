package winhud

import (
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

// points sends the mouse to p at (x, y) points, as AppKit does. A drag stays with the window it
// began in, wherever it goes.
func (r *macRig) points(p *macPanel, own bool, evs ...cocoa.Pointer) {
	r.t.Helper()
	time.Sleep(3 * time.Millisecond)
	for _, ev := range evs {
		r.main(func() {
			ev.At, ev.Own = r.m.uptime(), own
			p.p.(*fakePanel).in(ev)
		})
	}
	r.idle()
}

func TestMacReplyIsRead(t *testing.T) {
	r := newMacRig(t)
	r.ctl.state(core.StateThinking)
	r.ctl.events <- core.Event{Kind: core.EvAssistantMessage, Text: numbered(40)}
	card := r.button(ActionReply)
	top := func() (s string) {
		r.main(func() { s = shownLines(*r.h.loop.frame)[0] })
		return s
	}

	r.points(card, true, cocoa.Pointer{Kind: cocoa.PointerWheel, Wheel: -1})
	if got := top(); got != "line 1" {
		t.Errorf("fazai's own wheel scrolled to %q", got)
	}
	r.points(card, false, cocoa.Pointer{Kind: cocoa.PointerWheel, Wheel: -1})
	if got := top(); got != "line 4" {
		t.Errorf("a notch shows %q first", got)
	}

	at := card.p.(*fakePanel).at
	drag := []cocoa.Pointer{{Kind: cocoa.PointerDown, X: 0.5, Y: 2}, {Kind: cocoa.PointerMove, X: at.W + 50, Y: 2},
		{Kind: cocoa.PointerUp, X: at.W + 50, Y: 2}}
	r.points(card, true, drag...)
	r.main(func() {
		if r.h.loop.painter.comp.reply.selected() {
			t.Error("fazai's own drag selected text")
		}
	})
	r.points(card, false, drag...)
	r.click(r.button(ActionCopy), true)
	r.idle()
	r.click(r.button(ActionCopy), false)
	r.idle()
	r.main(func() {
		if len(r.m.copied) != 1 || r.m.copied[0] != "line 4" {
			t.Errorf("copied %q", r.m.copied)
		}
	})
}
