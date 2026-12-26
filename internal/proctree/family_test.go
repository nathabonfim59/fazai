package proctree

import (
	"slices"
	"strings"
	"testing"
)

func proc(pid, parent int, start uint64, name string) Proc {
	return Proc{ID: ID{pid, start}, Parent: parent, Group: pid, Name: name}
}

func TestFamilyKeepsWhatWasSeenOnce(t *testing.T) {
	marks := map[int]bool{40: true}
	read := map[int]int{}
	f := NewFamily(ID{10, 100}, func(pid int) bool { read[pid]++; return marks[pid] })
	sh := proc(10, 5, 100, "sh")
	other := proc(20, 1, 150, "other") // starts meanwhile, not ours
	f.Observe([]Proc{sh, proc(12, 11, 102, "grandchild"), proc(11, 10, 101, "child"), other, proc(9, 1, 50, "old")})
	if got := strings.Join(Names(f.Running()), " "); got != "child grandchild sh" {
		t.Fatalf("members %q", got)
	}
	// The child is gone, so its own child is an orphan in another session; 40 was never seen
	// with its parent; 11 is reused by a stranger, whose child isn't ours either.
	sh.Exiting = true
	group := proc(30, 1, 160, "ingroup")
	group.Group = 10
	f.Observe([]Proc{sh, proc(12, 1, 102, "grandchild"), other, proc(40, 1, 170, "daemon"), group,
		proc(11, 1, 180, "stranger"), proc(13, 11, 181, "its-child")})
	if got := strings.Join(Names(f.Running()), " "); got != "daemon grandchild ingroup" {
		t.Errorf("members %q", got)
	}
	f.Observe([]Proc{sh, other, proc(12, 1, 190, "reused")})
	if got := f.Running(); len(got) != 0 {
		t.Errorf("a reused pid counts as ours: %+v", got)
	}
	if read[9] != 0 || read[20] != 1 {
		t.Errorf("marks read: %v", read)
	}
}

func TestMark(t *testing.T) {
	env := []string{"A=1"}
	one, m1 := Mark(env)
	_, m2 := Mark(env)
	if len(env) != 1 || len(one) != 2 || one[1] != m1 || m1 == m2 || len(m1) < len(MarkName)+20 {
		t.Errorf("%q, %q, %q", one, m1, m2)
	}
	if again, m := Mark(one); m != m1 || !slices.Equal(again, one) {
		t.Errorf("a mark that was there became %q", m)
	}
	if _, m := Mark([]string{MarkName + "="}); len(m) < len(MarkName)+20 {
		t.Errorf("an empty mark was taken: %q", m)
	}
}
