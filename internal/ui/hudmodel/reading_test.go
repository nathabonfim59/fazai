package hudmodel

import "testing"

func TestReading(t *testing.T) {
	var r Reading
	if r.All(1) {
		t.Error("read before anything was shown")
	}
	r.Show(0, 3)
	r.Show(8, 10) // a jump to the end
	if r.All(10) || r.Seen() != 3 {
		t.Errorf("a jump counts: %d", r.Seen())
	}
	r.Show(3, 6)
	r.Show(1, 4) // back up loses nothing
	if r.Seen() != 6 {
		t.Errorf("seen %d, want 6", r.Seen())
	}
	r.Show(5, 10)
	if !r.All(10) || r.All(11) {
		t.Errorf("seen %d, want 10", r.Seen())
	}
	if r.Restart(); r.All(1) {
		t.Error("read after a restart")
	}
}
