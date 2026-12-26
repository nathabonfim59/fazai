package winhud

import "testing"

// The clipboard itself is not touched here: it is the user's.
func TestCopiedLinesEndAsWindowsDoes(t *testing.T) {
	if got := windowsLines("a\nb\r\nc\r"); got != "a\r\nb\r\nc\r" {
		t.Errorf("%q", got)
	}
}

func TestOneCopyAtATime(t *testing.T) {
	p := &winPlatform{}
	p.copying.Store(true)
	var got error
	p.copyText("words", func(err error) { got = err })
	if got != errCopying {
		t.Errorf("a second copy ends with %v", got)
	}
}
