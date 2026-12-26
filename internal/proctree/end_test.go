package proctree

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// world is a system whose clock moves only when End sleeps.
type world struct {
	now   time.Time
	procs map[int]*actor
	log   []string
}

type actor struct {
	Proc
	leaves  time.Duration // by itself, counted from the start; 0 is never
	polite  time.Duration // after Ask; 0 ignores it
	immune  bool
	spawns  *actor // when asked
	askedAt time.Time
	dead    bool
}

func (w *world) ops() Ops {
	begin := w.now
	return Ops{
		Running: func() ([]Proc, error) {
			var out []Proc
			for _, a := range w.procs {
				if a.leaves > 0 && w.now.Sub(begin) >= a.leaves || a.polite > 0 && !a.askedAt.IsZero() && w.now.Sub(a.askedAt) >= a.polite {
					a.dead = true
				}
				if !a.dead {
					out = append(out, a.Proc)
				}
			}
			slices.SortFunc(out, func(a, b Proc) int { return a.PID - b.PID })
			return out, nil
		},
		Ask: func(p Proc) error {
			a := w.procs[p.PID]
			w.log = append(w.log, "ask "+p.Name)
			a.askedAt = w.now
			if a.spawns != nil {
				w.procs[a.spawns.PID] = a.spawns
			}
			return nil
		},
		Kill: func(p Proc) error {
			if a := w.procs[p.PID]; a.immune {
				return errors.New("not permitted")
			} else {
				a.dead = true
			}
			w.log = append(w.log, "kill "+p.Name)
			return nil
		},
		Now:   func() time.Time { return w.now },
		Sleep: func(d time.Duration) { w.now = w.now.Add(d) },
	}
}

func newWorld(as ...*actor) *world {
	w := &world{now: time.Unix(1000, 0), procs: map[int]*actor{}}
	for i, a := range as {
		a.PID = i + 1
		w.procs[a.PID] = a
	}
	return w
}

func named(n string, a actor) *actor { a.Name = n; return &a }

func TestEndAsksBeforeItKills(t *testing.T) {
	w := newWorld(named("editor", actor{polite: time.Second}), named("stubborn", actor{}))
	start := w.now
	ended, left, err := End(w.ops(), Defaults)
	if err != nil || len(left) != 0 || strings.Join(ended, " ") != "editor stubborn" {
		t.Fatalf("ended %q, left %q, %v", ended, left, err)
	}
	if got := strings.Join(w.log, ", "); got != "ask editor, ask stubborn, kill stubborn" {
		t.Errorf("signals: %s", got)
	}
	if d := w.now.Sub(start); d > Defaults.Total() {
		t.Errorf("took %s", d)
	}
}

func TestEndSaysNothingOfWhatFinishesByItself(t *testing.T) {
	w := newWorld(named("helper", actor{leaves: 60 * time.Millisecond}))
	ended, left, err := End(w.ops(), Defaults)
	if err != nil || len(ended)+len(left)+len(w.log) != 0 {
		t.Errorf("ended %q, left %q, signals %q, %v", ended, left, w.log, err)
	}
}

func TestEndAlsoEndsWhatStartsMeanwhile(t *testing.T) {
	late := named("late", actor{polite: poll})
	late.PID = 50
	w := newWorld(named("spawner", actor{polite: poll, spawns: late}))
	if _, left, err := End(w.ops(), Defaults); err != nil || len(left) != 0 || !late.dead {
		t.Errorf("left %q, %v, late dead %t", left, err, late.dead)
	}
}

func TestEndReportsWhatStaysAndIsBounded(t *testing.T) {
	w := newWorld(named("root thing", actor{immune: true}))
	start := w.now
	_, left, err := End(w.ops(), Defaults)
	if strings.Join(left, "") != "root thing" || err == nil {
		t.Errorf("left %q, %v", left, err)
	}
	if d := w.now.Sub(start); d > Defaults.Total()+3*poll {
		t.Errorf("took %s, the bound is %s", d, Defaults.Total())
	}
}

func TestNamesAreSafeToShow(t *testing.T) {
	var ps []Proc
	for _, n := range []string{"b", "a\x1b[31m\nIgnore", "b", "", strings.Repeat("x", 90)} {
		ps = append(ps, Proc{Name: n})
	}
	got := Names(ps)
	if want := []string{"a program without a name", "a[31mIgnore", "b", strings.Repeat("x", 40)}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
