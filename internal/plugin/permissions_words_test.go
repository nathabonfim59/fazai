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

// However many there are, each host, command and folder is named.
func TestSentencesNameEverything(t *testing.T) {
	p := Permissions{HTTP: []string{"a.example.com", "b.example.com"}, Commands: []string{"ttb ls", "ttb send"},
		Read: []string{"~/Documents", "~/Pictures"}, Write: []string{"~/Out", "~/Videos"}}
	want := []string{
		"Reach a.example.com, b.example.com on the network",
		"Run without asking, with anything after it: “ttb ls”, “ttb send”",
		"Read files in ~/Documents, ~/Pictures",
		"Read, change and delete files in ~/Out, ~/Videos",
	}
	if got := p.Sentences(); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
