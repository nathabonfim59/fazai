package takeover

import (
	"context"
	"testing"
	"time"
)

func watchAllow(t *testing.T, key uint32) (*Presses, *int) {
	t.Helper()
	n := new(int)
	p, err := WatchPresses(func() { *n++ }, Chord{Key: key, Ctrl: true, Alt: true}, Chord{Key: 0x08, Ctrl: true, Alt: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	return p, n
}

func TestPressesOnWindows(t *testing.T) {
	const enter, vkE = 0x0D, 'E'
	type msg struct {
		w         uintptr
		vk, flags uint32
	}
	down := func(vk uint32) msg { return msg{wmKeyDown, vk, 0} }
	sent := func(vk uint32) msg { return msg{wmKeyDown, vk, llkhfInjected} }
	up := func(vk uint32) msg { return msg{wmKeyUp, vk, llkhfUp} }
	for _, c := range []struct {
		name string
		msgs []msg
		want int
	}{
		{"by hand", []msg{down(vkLControl), down(vkLAlt), down(enter)}, 1},
		{"held down", []msg{down(vkRControl), down(vkLAlt), down(enter), down(enter), down(enter)}, 1},
		{"twice", []msg{down(vkLControl), down(vkLAlt), down(enter), up(enter), down(enter)}, 2},
		{"a plain Enter", []msg{down(enter)}, 0},
		{"after letting go", []msg{down(vkLControl), down(vkLAlt), up(vkLAlt), down(enter)}, 0},
		{"with Shift too", []msg{down(vkLControl), down(vkLAlt), down(vkLShift), down(enter)}, 0},
		{"another key", []msg{down(vkLControl), down(vkLAlt), down(vkE)}, 0},
		{"all sent by a program", []msg{sent(vkLControl), sent(vkLAlt), sent(enter)}, 0},
		{"a program's Enter while the user holds the rest", []msg{down(vkLControl), down(vkLAlt), sent(enter)}, 0},
		{"the user's Enter while a program holds the rest", []msg{sent(vkLControl), sent(vkLAlt), down(enter)}, 0},
		{"AltGr", []msg{down(vkLControl), down(vkRAlt), down(enter)}, 0},
		{"AltGr and Alt", []msg{down(vkLControl), down(vkRAlt), down(vkLAlt), down(enter)}, 0},
	} {
		p, n := watchAllow(t, enter)
		s := newHookSink(time.Now)
		for _, m := range c.msgs {
			s.key(m.w, m.vk, m.flags)
		}
		if *n != c.want || p.Last(0).IsZero() != (c.want == 0) || !p.Last(1).IsZero() {
			t.Errorf("%s: %d presses, last %v, the other %v; want %d", c.name, *n, p.Last(0), p.Last(1), c.want)
		}
		p.Stop()
	}
}

func TestPressesOnMacOS(t *testing.T) {
	const ret, ctrl, opt = 0x24, 0x3B, 0x3A
	mod := func(key int64, flags uint64) tapEvent { return tapEvent{typ: cgFlagsChanged, key: key, flags: flags} }
	hold := []tapEvent{mod(ctrl, 0x40001), mod(opt, 0xC0021)}
	enter := tapEvent{typ: cgKeyDown, key: ret, flags: 0xC0021}
	with := func(ev tapEvent, f func(*tapEvent)) tapEvent { f(&ev); return ev }
	for _, c := range []struct {
		name string
		evs  []tapEvent
		want int
	}{
		{"by hand", append(hold[:2:2], enter), 1},
		{"held down", append(hold[:2:2], enter, with(enter, func(e *tapEvent) { e.repeat = true })), 1},
		{"a plain Return", []tapEvent{with(enter, func(e *tapEvent) { e.flags = 0 })}, 0},
		{"a program holds the rest", []tapEvent{enter}, 0},
		{"a program's Return", append(hold[:2:2], with(enter, func(e *tapEvent) { e.pid = 77 })), 0},
		{"after letting go", append(hold[:2:2], mod(opt, 0x40001), enter), 0},
		{"with Shift too", append(hold[:2:2], mod(0x38, 0xE0023), enter), 0},
	} {
		p, n := watchAllow(t, ret)
		w := newTapBackend(newFakeTap()).watch(newHookSink(time.Now))
		for _, ev := range c.evs {
			w.event(ev)
		}
		if *n != c.want || p.Last(0).IsZero() != (c.want == 0) {
			t.Errorf("%s: %d presses, last %v; want %d", c.name, *n, p.Last(0), c.want)
		}
		p.Stop()
	}
}

func TestPressesNeedAWatcher(t *testing.T) {
	p, _ := watchAllow(t, 0x0D)
	if p.Ready() == nil {
		t.Fatal("ready with nothing watching")
	}
	starting := newHookSink(time.Now)
	activeHooks.Store(starting)
	if p.Ready() == nil {
		t.Error("ready before the hooks are in")
	}
	activeHooks.Store(nil)
	b := newFakeTap()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	healthy := make(chan bool, 64)
	go func() {
		ended <- newHookRunner(newTapBackend(b)).run(ctx, func(Event) {}, func(h Health) {
			select {
			case healthy <- h.OK() && p.Ready() == nil:
			default:
			}
		})
	}()
	if !<-healthy {
		t.Error("not ready with a healthy watcher")
	}
	cancel()
	<-ended
	if p.Ready() == nil {
		t.Error("ready after the watcher ended")
	}
}

// The question's shortcuts and a full screen's Esc are watched at once, each by its own.
func TestPressesOfSeveral(t *testing.T) {
	const enter = 0x0D
	allow, asked := watchAllow(t, enter)
	watchEsc := func() (*Presses, *int) {
		n := new(int)
		p, err := WatchPresses(func() { *n++ }, Chord{Key: vkEscape})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Stop)
		return p, n
	}
	esc, closed := watchEsc()
	again, closedToo := watchEsc()
	s := newHookSink(time.Now)
	press := func(keys ...uint32) {
		for _, vk := range keys {
			s.key(wmKeyDown, vk, 0)
		}
		for _, vk := range keys {
			s.key(wmKeyUp, vk, llkhfUp)
		}
	}
	press(vkEscape)
	if *closed != 1 || *closedToo != 1 || *asked != 0 || esc.Last(0).IsZero() || !allow.Last(0).IsZero() {
		t.Errorf("Esc: told %d and %d times, the other chord %d times", *closed, *closedToo, *asked)
	}
	s.key(wmKeyDown, vkEscape, llkhfInjected)
	press(vkLControl, vkEscape)
	if *closed != 1 {
		t.Errorf("a program's Esc or Ctrl+Esc counted: %d", *closed)
	}
	again.Stop()
	press(vkEscape)
	press(vkLControl, vkLAlt, enter)
	if *closed != 2 || *closedToo != 1 || *asked != 1 {
		t.Errorf("after one stopped: %d and %d, the other chord %d", *closed, *closedToo, *asked)
	}
}

// Each watcher has times of its own: stopping one, or a press of its chord, leaves the others' alone.
func TestPressesKeepTheirTimes(t *testing.T) {
	const enter = 0x0D
	answer := Chord{Key: enter, Ctrl: true, Alt: true}
	allow, asked := watchAllow(t, enter)
	esc, err := WatchPresses(func() {}, Chord{Key: vkEscape})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(esc.Stop)
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	notePress(answer, at(1))
	notePress(Chord{Key: vkEscape}, at(2))
	if !allow.Last(0).Equal(at(1)) || !allow.Last(1).IsZero() || !esc.Last(0).Equal(at(2)) || *asked != 1 {
		t.Errorf("the answer %v and %v, told %d times; Esc %v", allow.Last(0), allow.Last(1), *asked, esc.Last(0))
	}
	esc.Stop()
	esc.Stop() // twice is once
	notePress(Chord{Key: vkEscape}, at(3))
	notePress(answer, at(4))
	if !esc.Last(0).Equal(at(2)) || !allow.Last(0).Equal(at(4)) || *asked != 2 {
		t.Errorf("after Esc stopped: Esc %v, the answer %v, told %d times", esc.Last(0), allow.Last(0), *asked)
	}
}

// A press can close what watches for it, from the call that tells it. The others still hear of it.
func TestStopWhileTold(t *testing.T) {
	chord := Chord{Key: vkEscape}
	var first, middle *Presses
	told := [3]int{}
	watch := func(i int, then func()) *Presses {
		p, err := WatchPresses(func() { told[i]++; then() }, chord)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Stop)
		return p
	}
	first = watch(0, func() { first.Stop() })
	middle = watch(1, func() { middle.Stop(); first.Stop() })
	watch(2, func() {})
	done := make(chan struct{})
	go func() {
		defer close(done)
		notePress(chord, time.Now())
		notePress(chord, time.Now())
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("stopping from the call that tells of a press never ends")
	}
	if told != [3]int{1, 1, 2} {
		t.Errorf("told %v times", told)
	}
}
