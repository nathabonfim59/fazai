package speech

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// toolLines holds titles each built-in tool really produces and what is said.
var toolLines = map[string][][2]string{
	"screenshot":         {{"Looking at the screen", "Looking at the screen"}, {"Looking closer", ""}},
	"click":              {{"Clicking “Send”", "Clicking “Send”"}, {"Clicking at (640, 82)", "Clicking"}, {"Clicking at (-1e+06, 82.5)", "Clicking"}},
	"double_click":       {{"Double-clicking “notes.txt”", "Double-clicking “notes.txt”"}},
	"right_click":        {{"Right-clicking at (1, 2)", "Right-clicking"}},
	"move":               {{"Moving the pointer “Send”", ""}, {"Moving the pointer at (1, 2)", ""}},
	"drag":               {{"Dragging from (1, 2) to (3, 4)", "Dragging"}, {"Dragging “the slider”", "Dragging “the slider”"}},
	"scroll":             {{"Scrolling down at (640, 400)", "Scrolling down"}, {"Scrolling up “the list”", "Scrolling up “the list”"}},
	"type_text":          {{"Typing “hunter2”", "Typing"}, {"Typing “the password”", "Typing"}, {"", "Typing"}},
	"press_keys":         {{"Pressing ctrl+shift+t", "Pressing ctrl+shift+t"}, {"Pressing enter", "Pressing enter"}, {"Pressing h", "Pressing"}, {"Pressing shift+h", "Pressing"}, {"Pressing 7", "Pressing"}},
	"windows":            {{"Listing windows", ""}},
	"focus_window":       {{"Focusing “Firefox”", "Focusing “Firefox”"}},
	"elements":           {{"Inspecting UI elements matching “hunter2”", ""}},
	"click_element":      {{"Toggling “Dark mode”", "Toggling “Dark mode”"}, {"Running expand on “Files”", "Running expand on “Files”"}, {"Running expand on “ana@example.com”", "Running expand"}},
	"set_text":           {{"Setting text in “hunter2”", "Setting text"}},
	"launch_app":         {{"Launching “org.gnome.Nautilus”", "Launching “org.gnome.Nautilus”"}},
	"open_url":           {{"Opening github.com", "Opening github.com"}, {"Opening a8f3k2x9.example.com", "Opening"}},
	"open_file":          {{"Opening “report 2026.pdf”", "Opening “report 2026.pdf”"}, {"Opening “/home/ana/secret.txt”", "Opening"}},
	"clipboard_get":      {{"Reading the clipboard", "Reading the clipboard"}},
	"clipboard_set":      {{"Copying to the clipboard", "Copying to the clipboard"}},
	"annotate":           {{"Circling an area", "Circling an area"}},
	"clear_annotations":  {{"Clearing annotations", ""}},
	"wait":               {{"Waiting 3 s", ""}},
	"run_command":        {{"Running a command", "Running a command"}, {"Running rm -rf ~", "Running a command"}},
	"browser_tabs":       {{"Listing browser tabs", ""}},
	"browser_activate":   {{"Activating “tab 1234567890” in the browser", "Activating tab in the browser"}},
	"browser_open":       {{"Opening “github.com” in the browser", "Opening “github.com” in the browser"}},
	"browser_close":      {{"Closing “Inbox” in the browser", "Closing “Inbox” in the browser"}},
	"browser_navigate":   {{"Navigating “github.com” in the browser", "Navigating “github.com” in the browser"}},
	"browser_snapshot":   {{"Reading the browser page", ""}},
	"browser_click":      {{"Clicking “@e12” in the browser", "Clicking in the browser"}, {"Clicking “Sign in” in the browser", "Clicking “Sign in” in the browser"}},
	"browser_fill":       {{"Filling “hunter2” in the browser", "Filling in the browser"}},
	"browser_select":     {{"Selecting “Country” in the browser", "Selecting “Country” in the browser"}},
	"browser_press":      {{"Pressing “Enter” in the browser", "Pressing “Enter” in the browser"}},
	"browser_scroll":     {{"Scrolling “@e3” in the browser", "Scrolling in the browser"}},
	"browser_text":       {{"Reading text in the browser", ""}},
	"browser_screenshot": {{"Looking at the browser tab", ""}},
	"browser_wait":       {{"Waiting in the browser", ""}},
}

func started(tool, title string) core.Event {
	return core.Event{Kind: core.EvStepStarted, Step: &core.Step{
		ID: "s1", Tool: tool, Title: title, Detail: "SECRET detail", Error: "SECRET error",
	}}
}

// A new tool fails here until rules says how it is spoken and toolLines shows it.
func TestEveryToolHasALine(t *testing.T) {
	reg, err := tools.New(tools.Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, tl := range reg.List() {
		listed[tl.Name] = true
		if _, ok := rules[tl.Name]; !ok {
			t.Errorf("%s: decide in line.go what it says", tl.Name)
		}
		if len(toolLines[tl.Name]) == 0 {
			t.Errorf("%s: no example in toolLines", tl.Name)
		}
	}
	for name := range rules {
		if !listed[name] {
			t.Errorf("%s is not a tool any more", name)
		}
	}
	for name, cases := range toolLines {
		for _, c := range cases {
			if got := lineOf(started(name, c[0])).text; got != c[1] {
				t.Errorf("%s %q: said %q, want %q", name, c[0], got, c[1])
			}
		}
	}
}

// Whatever a title holds, fields other than it are never read, and what is private never comes out.
func TestLinesHoldNothingPrivate(t *testing.T) {
	secrets := []string{
		"ana@example.com", "sk-ant-api03-Xy7Zq9LmN2pQ", "Fy4x9Kq2", "4111 1111 1111 1111", "483920",
		"p@ssw0rd", "https://x.test/?t=1", "/home/ana/tax.pdf", `C:\Users\ana`, "password: hunter2",
		"550e8400-e29b-41d4-a716-446655440000", strings.Repeat("long name ", 6),
	}
	names := []string{"some_plugin"}
	for name := range rules {
		names = append(names, name)
	}
	for _, name := range names {
		for _, secret := range secrets {
			for _, title := range []string{"Clicking “" + secret + "”", "Clicking “" + secret, "Clicking “a” “" + secret + "” in the browser"} {
				got := lineOf(started(name, title)).text
				for _, w := range strings.Fields(secret) {
					if len(w) > 3 && strings.Contains(got, w) {
						t.Errorf("%s %q: said %q", name, title, got)
						break
					}
				}
				if strings.Contains(got, "SECRET") {
					t.Errorf("%s: said the detail or error: %q", name, got)
				}
			}
		}
	}
	for _, name := range []string{"type_text", "set_text", "browser_fill"} {
		if got := lineOf(started(name, "Typing “hello”")).text; strings.Contains(got, "hello") {
			t.Errorf("%s said what was typed: %q", name, got)
		}
	}
}

func TestPluginLines(t *testing.T) {
	for title, want := range map[string]string{
		"Making a video":          "Making a video",
		"Making\na\u202e video\t": "Making a video",
		"Rendering the opening scene of the very long holiday video for Ana": "Rendering the opening scene of the very long holiday video",
		strings.Repeat("x", 80):                 "",
		"Signing in with token: abc":            "Signing in with",
		"Mailing ana@example.com now":           "Mailing now",
		"Paying with 4111 1111 1111 1111 today": "Paying with today",
		"":                                      "",
	} {
		got := lineOf(started("video_maker_make", title)).text
		if got != want {
			t.Errorf("%q: said %q, want %q", title, got, want)
		}
		if utf8.RuneCountInString(got) > maxTitle || strings.ContainsAny(got, "\r\n") {
			t.Errorf("%q: %q is too long or more than one line", title, got)
		}
	}
}

// The questions are matched with the orchestrator's source, so a reworded one isn't lost silently.
func TestApprovalLines(t *testing.T) {
	src, err := os.ReadFile("../orchestrator/calls.go")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`a\.Title, a\.Risk = ("[^"]*")`).FindAllStringSubmatch(string(src), -1)
	if len(found) == 0 {
		t.Fatal("no approval titles in calls.go")
	}
	for _, m := range found {
		if title := strings.Trim(m[1], `"`); !approvalTitles[title] {
			t.Errorf("approval title %q isn't in approvalTitles", title)
		}
	}
	ask := func(title string) line {
		return lineOf(core.Event{Kind: core.EvApprovalRequested, Approval: &core.Approval{ID: "a", Title: title, Detail: "rm -rf ~", Risk: "risk"}})
	}
	if l := ask("Run this command?"); l.text != "I need your answer. Run this command?" || l.kind != kindUrgent {
		t.Errorf("approval = %+v", l)
	}
	if l := ask("Send “hunter2” to Ana?"); l.text != "I need your answer." {
		t.Errorf("unknown title = %q", l.text)
	}
}

func TestOtherEventLines(t *testing.T) {
	if l := lineOf(core.Event{Kind: core.EvError, Text: "open /home/ana/x: denied"}); l.text != "Something went wrong" {
		t.Errorf("error = %q", l.text)
	}
	for _, ev := range []core.Event{
		{Kind: core.EvNotice, Text: "Speech is off for now"},
		{Kind: core.EvStepFinished, Step: &core.Step{Tool: "click", Title: "Clicking “Send”", Status: core.StepFailed, Error: "x"}},
		{Kind: core.EvApprovalResolved, Approval: &core.Approval{Title: "Run this command?"}},
		{Kind: core.EvUserMessage, Text: "hi"}, {Kind: core.EvState, State: core.StatePaused, Text: "Paused"},
		{Kind: core.EvStepStarted}, {Kind: core.EvApprovalRequested},
	} {
		if l := lineOf(ev); l.kind != kindNone || l.text != "" {
			t.Errorf("%s said %q", ev.Kind, l.text)
		}
	}
}

func TestReplyText(t *testing.T) {
	for md, want := range map[string]string{
		"Done. I also closed it.":                                "Done.",
		"**All set!** Ana has it":                                "All set!",
		"It costs 3.50 now. Buy?":                                "It costs 3.50 now.",
		"See [the docs](https://x.test/a). More":                 "See the docs.",
		"It is at https://x.test/a. More":                        "It is at.",
		"I wrote to ana@example.com. Then left.":                 "I wrote to.",
		"# Title\n\n```go\nfmt.Println(1)\n```\n\nIt works now.": "It works now.",
		"- one\n  more of one\n- two\n\nBoth are open.":          "Both are open.",
		"| a | b |\n|---|---|\n| 1 | 2 |\n\nThat is the table.":  "That is the table.",
		"```\nonly code\n```":                                    "",
		"The password is hunter2. Keep it.":                      "",
		"A senha é hunter2.":                                     "",
		"Enviei para a Dra. Ana, e ela já viu. Mais?":            "Enviei para a Dra. Ana, e ela já viu.",
		"The meeting is on 12/25/2026. Bye.":                     "The meeting is on 12/25/2026.",
		"":                                                       "",
		"The file\nis open. Next":                                "The file is open.",
	} {
		if got := replyText(md); got != want {
			t.Errorf("%q: %q, want %q", md, got, want)
		}
	}
	long := replyText(strings.Repeat("word ", 100))
	if n := utf8.RuneCountInString(long); n > maxReply || n < maxReply-10 {
		t.Errorf("a long sentence was cut to %d characters", n)
	}
}

func TestGuessLang(t *testing.T) {
	for _, c := range []struct{ text, hint, want string }{
		{"I opened the calendar and added lunch.", "pt-BR", "en"},
		{"Done.", "pt-BR", "en"},
		{"Abri a agenda e adicionei o almoço.", "en", "pt"},
		{"Pronto.", "", "pt"},
		{"Não encontrei nada.", "", "pt"},
		{"Spotify", "pt_BR", "pt"},
		{"Spotify", "en-US", "en"},
		{"Spotify", "", ""},
		{"Spotify", "fr", ""},
		{"El archivo de Ana ya está listo y abierto.", "", ""},
		{"Das Fenster ist jetzt offen.", "", ""},
	} {
		if got := guessLang(c.text, c.hint); got != c.want {
			t.Errorf("%q (%s): %q, want %q", c.text, c.hint, got, c.want)
		}
	}
}
