package stage

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
)

func TestKeyNames(t *testing.T) {
	for _, c := range []struct {
		sym  uint
		r    rune
		want string
	}{{0xff53, 0, "right"}, {0xff98, 0, "right"}, {' ', ' ', "space"}, {0xff8d, '\r', "enter"}, {'n', 'n', "n"},
		{0xe7, 'ç', "ç"}, {symEscape, 0x1b, ""}, {0xffe1, 0, ""}} {
		if got := keyName(c.sym, c.r); got != c.want {
			t.Errorf("key %#x is %q, want %q", c.sym, got, c.want)
		}
	}
	if kit.Repeats("n") || !kit.Repeats("down") {
		t.Error("only arrows repeat")
	}
}
