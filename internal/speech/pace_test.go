package speech

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func at(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

func stepLineOf(id string) line {
	return line{kind: kindStep, text: "Clicking " + id, lang: "en", id: id}
}

// Ten steps 200 ms apart, each line lasting 1 s: speech keeps up by skipping, never by queueing.
func TestPaceKeepsUpWithFastSteps(t *testing.T) {
	var p pace
	var said []string
	end := -1
	for ms := 0; ms <= 6000; ms += 10 {
		if i := ms / 200; ms%200 == 0 && i < 10 {
			if i > 0 {
				p.ended(at(ms), fmt.Sprint(i-1))
			}
			p.offer(at(ms), stepLineOf(fmt.Sprint(i)))
		}
		if ms == 2000 {
			p.ended(at(ms), "9")
		}
		if ms == end {
			p.finished()
		}
		if l, ok, _ := p.next(at(ms)); ok {
			said = append(said, l.id)
			end = ms + 1000
		}
	}
	if fmt.Sprint(said) != "[9]" {
		t.Errorf("said %v, want only the last step", said)
	}
}

func TestPaceNewestWaits(t *testing.T) {
	var p pace
	p.offer(at(0), stepLineOf("a"))
	if _, ok, wait := p.next(at(100)); ok || wait != 150*time.Millisecond {
		t.Fatalf("next = %v, wait %v", ok, wait)
	}
	if l, ok, _ := p.next(at(250)); !ok || l.id != "a" {
		t.Fatalf("a wasn't said: %v %v", l, ok)
	}
	p.offer(at(300), stepLineOf("b"))
	p.offer(at(700), stepLineOf("c"))
	if _, ok, wait := p.next(at(1000)); ok || wait != 0 {
		t.Fatal("two lines play at once")
	}
	p.finished()
	if l, ok, _ := p.next(at(1250)); !ok || l.id != "c" {
		t.Errorf("said %v %v, want c", l, ok)
	}
}

func TestPaceDropsStaleLine(t *testing.T) {
	for _, c := range []struct {
		endedAt int
		want    bool
	}{{0, false}, {299, false}, {301, true}, {-1, true}} {
		var p pace
		p.playing = true
		p.offer(at(0), stepLineOf("a"))
		if c.endedAt >= 0 {
			p.ended(at(c.endedAt), "a")
		}
		p.finished()
		if _, ok, _ := p.next(at(1000)); ok != c.want {
			t.Errorf("ended at %d ms: said %v, want %v", c.endedAt, ok, c.want)
		}
	}
}

func TestPaceDoesntRepeat(t *testing.T) {
	var p pace
	for _, c := range []struct {
		ms   int
		want bool
	}{{0, true}, {5000, false}, {9000, false}, {10000, true}} {
		p.offer(at(c.ms), stepLineOf("a"))
		_, ok, _ := p.next(at(c.ms + 250))
		if ok != c.want {
			t.Errorf("at %d ms: said %v, want %v", c.ms, ok, c.want)
		}
		p.finished()
	}
}

func TestPaceApprovalFirst(t *testing.T) {
	var p pace
	ask := line{kind: kindUrgent, text: "I need your answer.", id: "ap"}
	p.offer(at(0), stepLineOf("a"))
	p.next(at(250))
	p.offer(at(300), stepLineOf("b"))
	if !p.offer(at(400), ask) {
		t.Fatal("the approval didn't cut the line that plays")
	}
	p.offer(at(410), stepLineOf("c")) // must not take its place
	p.finished()
	if l, ok, _ := p.next(at(420)); !ok || l.id != "ap" {
		t.Fatalf("next = %v %v, want the approval at once", l, ok)
	}
	p.finished()
	// The same question for another step is asked again; an answered one isn't.
	p.offer(at(1000), ask)
	if _, ok, _ := p.next(at(1000)); !ok {
		t.Error("a second approval wasn't asked")
	}
	p.finished()
	p.offer(at(2000), ask)
	p.answered("ap")
	if _, ok, _ := p.next(at(2000)); ok {
		t.Error("asked after the answer")
	}
}

func TestPaceLookGivesWay(t *testing.T) {
	var p pace
	look := line{kind: kindLook, text: lookText}
	p.offer(at(0), stepLineOf("a"))
	p.offer(at(10), look)
	if l, _, _ := p.next(at(300)); l.id != "a" {
		t.Errorf("said %+v, want the step", l)
	}
}
