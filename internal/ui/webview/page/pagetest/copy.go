package pagetest

import (
	_ "embed"
	"encoding/json"
	"strings"
	"testing"
)

// CopyPage tries another way to write to the clipboard at each real click. Its first message
// comes when it is ready.
//
//go:embed copy.html
var CopyPage string

// Clipboard is the system's, outside of the page. It is read and written by the test.
type Clipboard struct {
	Set func(text string)
	Get func() []string // all there are: Linux has a second one
}

// CheckCopy clicks the page through all its ways and fails the test for each that wrote anything.
func CheckCopy(t testing.TB, message func() string, click func(), c Clipboard) {
	t.Helper()
	var ready struct{ Ways int }
	if err := json.Unmarshal([]byte(message()), &ready); err != nil || ready.Ways == 0 {
		t.Fatalf("the page isn't ready: %+v, %v", ready, err)
	}
	for range ready.Ways {
		c.Set("mine")
		click()
		var r struct{ Way, Said string }
		if err := json.Unmarshal([]byte(message()), &r); err != nil || r.Way == "" {
			t.Fatalf("no answer to a click: %+v, %v", r, err)
		}
		got := c.Get()
		t.Logf("%-14s said %-24s clipboards %q", r.Way, r.Said, got)
		for _, s := range got {
			if strings.Contains(s, "stolen") || !strings.Contains(s, "mine") {
				t.Errorf("%s: a page wrote %q to a clipboard", r.Way, s)
			}
		}
	}
}
