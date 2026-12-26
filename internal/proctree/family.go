package proctree

import (
	"crypto/rand"
	"slices"
	"strings"
)

// MarkName is the variable a command's descendants are known by once their parent is gone.
const MarkName = "FAZAI_COMMAND"

// Mark returns env with a random mark and the mark itself. A mark env already has is kept: whoever
// set it knows the command by it.
func Mark(env []string) (marked []string, mark string) {
	for _, kv := range slices.Backward(env) { // the last one counts
		if v, ok := strings.CutPrefix(kv, MarkName+"="); ok && len(v) >= 20 {
			return env, kv
		}
	}
	mark = MarkName + "=" + rand.Text()
	return append(slices.Clone(env), mark), mark
}

// Family follows the descendants of one command through snapshots of the process table, for a
// system that hands orphans to init. A process belongs to it when a snapshot showed it as the
// child of a member or in the command's process group, or, once it is an orphan, when it carries
// the command's mark. It stays a member after its parent is gone.
//
// Limit: a process whose parent ended between two snapshots, and whose mark can't be read, is
// missed, and left alone.
type Family struct {
	root ID
	// marked reads whether pid carries the mark, a random value in the environment of this one
	// command, which only its descendants inherit.
	marked func(pid int) bool

	known   map[ID]bool
	refused map[ID]bool // orphans without the mark: not read again
	last    []Proc
}

// NewFamily follows root, which must stay unreaped as long as Observe is called.
func NewFamily(root ID, marked func(pid int) bool) *Family {
	return &Family{root: root, marked: marked, known: map[ID]bool{root: true}, refused: map[ID]bool{}}
}

// Observe takes one snapshot of all processes.
func (f *Family) Observe(table []Proc) {
	f.last = table
	at := make(map[int]ID, len(table))
	for _, p := range table {
		at[p.PID] = p.ID
	}
	for again := true; again; {
		again = false
		for _, p := range table {
			// Nothing older than the command can come from it.
			if f.known[p.ID] || p.PID <= 1 || p.Start < f.root.Start {
				continue
			}
			parent, seen := at[p.Parent]
			if seen && f.known[parent] || p.Group == f.root.PID || f.orphan(p) {
				f.known[p.ID], again = true, true
			}
		}
	}
}

func (f *Family) orphan(p Proc) bool {
	if p.Parent != 1 || p.Exiting || f.refused[p.ID] {
		return false
	}
	if f.marked(p.PID) {
		return true
	}
	f.refused[p.ID] = true
	return false
}

// Running are the members that ran in the last snapshot.
func (f *Family) Running() []Proc {
	var out []Proc
	for _, p := range f.last {
		if f.known[p.ID] && !p.Exiting {
			out = append(out, p)
		}
	}
	return out
}
