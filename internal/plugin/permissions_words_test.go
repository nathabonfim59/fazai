package plugin

import (
	"slices"
	"strings"
	"testing"
)

func TestToolSentences(t *testing.T) {
	p := Permissions{Tools: []string{"windows", "click", "type_text", "elements", "run_command", "odd", "plugin:ttb"}}
	got := p.Sentences()
	if n := len(got); n != 5 {
		t.Errorf("%d lines: %q", n, got)
	}
	for _, want := range []string{"open windows", "Click, type", "Run any command", "fazai's odd tool"} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("nothing says %q: %q", want, got)
		}
	}
	// One line for many tools must not make them one permission.
	if covered((&Permissions{Tools: []string{"windows"}}).keys(), (&Permissions{Tools: []string{"elements"}}).keys()) {
		t.Error("agreeing to one tool gave another that is worded the same")
	}
}
