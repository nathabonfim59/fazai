package winhud

import (
	"testing"
	"time"
)

func TestFullKeys(t *testing.T) {
	start := time.Unix(1000, 0)
	var k fullKeys
	k.begin(start)
	for _, c := range []struct {
		what      string
		after     time.Duration
		at        keyboardAt
		take, esc bool
		looks     bool // again, without being told of a change
	}{
		{"it has the keyboard, which may not last", 0, keysOurs, false, false, true},
		{"lost at once to a window underneath", 100 * time.Millisecond, keysUnseen, true, true, true},
		{"the user is in a window beside it already", 200 * time.Millisecond, keysElsewhere, false, false, true},
		{"it kept it", 2 * time.Second, keysOurs, false, false, false},
		{"a window underneath has it for good", 2 * time.Second, keysUnseen, false, true, true},
		{"the user went to another monitor", time.Minute, keysElsewhere, false, false, true},
		{"and came back to a window underneath", time.Hour, keysUnseen, false, true, true},
	} {
		take, esc, wait := k.next(start.Add(c.after), c.at)
		if take != c.take || esc != c.esc || (wait > 0) != c.looks {
			t.Errorf("%s: take %t, Esc %t, look again in %v", c.what, take, esc, wait)
		}
	}
	k.begin(start.Add(2 * time.Hour))
	if take, _, _ := k.next(start.Add(2*time.Hour), keysUnseen); !take {
		t.Error("after another turn it doesn't take the keyboard again")
	}
}
