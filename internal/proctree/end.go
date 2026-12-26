// Package proctree ends everything a command leaves behind, also what moved to a session of its
// own. Only processes proven to come from the command are ever signalled.
//
// Linux runs the command under a keeper (keeper_linux.go), which orphans are handed to. macOS has
// nothing like it and follows the process table instead (family.go). Windows uses Job Objects
// (internal/winsys).
package proctree

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// ID is one process incarnation: a pid alone could be reused.
type ID struct {
	PID   int
	Start uint64 // in the system's own unit
}

// Proc is one entry of the process table.
type Proc struct {
	ID
	Parent, Group int
	Name          string // the program's name, never its arguments: those can hold secrets
	Exiting       bool   // runs no more code of its own
}

// Limits bound the end of a command's processes.
type Limits struct {
	Settle time.Duration // for what is just finishing by itself, before anything is signalled
	Grace  time.Duration // between the request to end and the kill
	Kill   time.Duration // for the kill to take effect
}

// Defaults are the limits every command gets. An editor or git finishes a write well within Grace.
var Defaults = Limits{Settle: 100 * time.Millisecond, Grace: 2 * time.Second, Kill: 3 * time.Second}

// Total is the longest an end can take.
func (l Limits) Total() time.Duration { return l.Settle + l.Grace + l.Kill }

const poll = 20 * time.Millisecond

// Ops are what End needs of a system.
type Ops struct {
	// Running lists the command's processes that still run.
	Running func() ([]Proc, error)
	// Ask requests an end (SIGTERM) and Kill forces it. Each must check that p is still that
	// very process. A process that is gone is no error.
	Ask, Kill func(p Proc) error

	Now   func() time.Time
	Sleep func(time.Duration)
}

// End ends everything Running lists: politely, then by force. ended names what still ran after
// Settle; left names what could not be ended.
func End(ops Ops, l Limits) (ended, left []string, err error) {
	if ops.Now == nil {
		ops.Now, ops.Sleep = time.Now, time.Sleep
	}
	wait := func(d time.Duration, each func([]Proc)) (procs []Proc, err error) {
		for end := ops.Now().Add(d); ; ops.Sleep(poll) {
			if procs, err = ops.Running(); err != nil || len(procs) == 0 {
				return nil, err
			}
			if each != nil {
				each(procs)
			}
			if !ops.Now().Before(end) {
				return procs, nil
			}
		}
	}
	procs, err := wait(l.Settle, nil)
	if err != nil || len(procs) == 0 {
		return nil, nil, err
	}
	ended = Names(procs)
	// Every round asks what is new: a process may start another while it ends.
	asked := map[ID]bool{}
	procs, err = wait(l.Grace, func(ps []Proc) {
		for _, p := range ps {
			if !asked[p.ID] {
				asked[p.ID] = true
				_ = ops.Ask(p) // a refusal shows as a process that stays
			}
		}
	})
	if err != nil || len(procs) == 0 {
		return ended, nil, err
	}
	var last error
	procs, err = wait(l.Kill, func(ps []Proc) {
		for _, p := range ps {
			if kerr := ops.Kill(p); kerr != nil {
				last = kerr
			}
		}
	})
	if err != nil || len(procs) == 0 {
		return ended, nil, err
	}
	return ended, Names(procs), last
}

// maxNames bounds what a result says of the processes that ended.
const maxNames = 8

// Names are the distinct program names of procs, sorted and safe to show.
func Names(procs []Proc) []string {
	var out []string
	for _, p := range procs {
		if n := plain(p.Name); !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out[:min(len(out), maxNames)]
}

// plain makes a name harmless: a process chooses its own.
func plain(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
	if r := []rune(strings.TrimSpace(name)); len(r) > 40 {
		name = string(r[:40])
	}
	if name = strings.TrimSpace(name); name == "" {
		return "a program without a name"
	}
	return name
}
