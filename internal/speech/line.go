package speech

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
)

// lineKind is how a line takes its turn (see pace).
type lineKind int

const (
	kindNone   lineKind = iota // nothing to say
	kindStep                   // what fazai is doing; stale soon after the step ended
	kindLook                   // "Looking at the screen", worth hearing once per turn
	kindUrgent                 // a question to the user: at once, ahead of everything
	kindReply                  // the end of a turn: the answer, or that it failed
)

// line is one thing to say.
type line struct {
	kind lineKind
	text string
	lang string
	id   string // the step or approval it is about
}

const (
	maxName  = 40 // characters of a quoted name; a longer one is dropped
	maxTitle = 60 // characters of a plugin's title
)

const (
	urgentPrefix = "I need your answer."
	errorText    = "Something went wrong"
	lookText     = "Looking at the screen"
)

// rule is how a built-in tool's title is spoken.
type rule int

const (
	saySilent  rule = iota // repeats between almost every action
	sayLook                // only the plain "Looking at the screen", once per turn
	sayTitle               // the title, cleaned
	sayBare                // the title without its quoted part, which may hold what is typed
	sayKeys                // the title, without a key that types a character
	sayTyping              // always "Typing"
	sayCommand             // always "Running a command"
)

// rules decides for every built-in tool. A test compares it with the registry, so a new tool can't
// be spoken, or treated as a plugin's, before someone decides here what it says.
var rules = map[string]rule{
	"screenshot":         sayLook,
	"click":              sayTitle,
	"double_click":       sayTitle,
	"right_click":        sayTitle,
	"move":               saySilent,
	"drag":               sayTitle,
	"scroll":             sayTitle,
	"type_text":          sayTyping,
	"press_keys":         sayKeys,
	"windows":            saySilent,
	"focus_window":       sayTitle,
	"elements":           saySilent,
	"click_element":      sayTitle,
	"set_text":           sayBare,
	"launch_app":         sayTitle,
	"open_url":           sayTitle,
	"open_file":          sayTitle,
	"clipboard_get":      sayTitle,
	"clipboard_set":      sayTitle,
	"annotate":           sayTitle,
	"clear_annotations":  saySilent,
	"wait":               saySilent,
	"run_command":        sayCommand,
	"browser_tabs":       saySilent,
	"browser_activate":   sayTitle,
	"browser_open":       sayTitle,
	"browser_close":      sayTitle,
	"browser_navigate":   sayTitle,
	"browser_snapshot":   saySilent,
	"browser_click":      sayTitle,
	"browser_fill":       sayBare,
	"browser_select":     sayTitle,
	"browser_press":      sayTitle,
	"browser_scroll":     sayTitle,
	"browser_text":       saySilent,
	"browser_screenshot": saySilent,
	"browser_wait":       saySilent,
}

// approvalTitles are the questions fazai itself asks. Any other title is left out: it could hold
// what the step is about to do, which stays on the screen.
var approvalTitles = map[string]bool{
	"Allow this for good?": true,
	"Allow this action?":   true,
	"Run this command?":    true,
	"Allow this step?":     true,
}

// lineOf turns an event into what is said about it. For a step it starts from Step.Title, the
// capsule's own words, and only removes from them. Details, risks and error texts are never read:
// they hold commands, typed text and paths. A notice says nothing, which also keeps the Speaker's
// own notices from being spoken.
func lineOf(ev core.Event) line {
	switch ev.Kind {
	case core.EvStepStarted:
		if ev.Step != nil {
			return stepLine(ev.Step.Tool, ev.Step.Title, ev.Step.ID)
		}
	case core.EvApprovalRequested:
		if a := ev.Approval; a != nil {
			text := urgentPrefix
			if approvalTitles[a.Title] {
				text += " " + a.Title
			}
			return line{kind: kindUrgent, text: text, lang: "en", id: a.ID}
		}
	case core.EvError:
		return line{kind: kindReply, text: errorText, lang: "en"}
	}
	return line{}
}

func stepLine(tool, title, id string) line {
	r, builtIn := rules[tool]
	l := line{kind: kindStep, lang: "en", id: id}
	switch {
	case !builtIn:
		l.text = shortenTitle(cleanTitle(title, true), maxTitle)
	case r == sayLook && title == lookText:
		l.kind, l.text = kindLook, lookText
	case r == sayTitle:
		l.text = cleanTitle(title, true)
	case r == sayBare:
		l.text = cleanTitle(title, false)
	case r == sayKeys:
		l.text = keysTitle(title)
	case r == sayTyping:
		l.text = "Typing"
	case r == sayCommand:
		l.text = "Running a command"
	}
	if l.text == "" {
		return line{}
	}
	return l
}

var (
	// coordinates are " at (640, 82)" and " from (1, 2) to (3, 4)": noise when heard.
	coordinates = regexp.MustCompile(` (?:at|from|to) \([^()]*\)`)
	elementRef  = regexp.MustCompile(`^@e\d+$`)
	tabNumber   = regexp.MustCompile(`^tab \d+$`)
	// dangling is a preposition whose object was dropped.
	dangling = regexp.MustCompile(` (?:in|on|at|to|from|of|with)$`)
)

// cleanTitle takes out of a title what shouldn't be heard. names keeps a quoted name when it is
// harmless; without it the quoted part always goes.
func cleanTitle(title string, names bool) string {
	title = plain(title)
	open, end := strings.Index(title, "“"), strings.LastIndex(title, "”")
	if open < 0 {
		return cleanWords(title)
	}
	// From the first quote to the last, because a name can hold quotes of its own. Without a
	// closing one, everything after the opening one is the name.
	before, name, after := title[:open], title[open+len("“"):], ""
	if end > open {
		name, after = title[open+len("“"):end], title[end+len("”"):]
	}
	before, after = cleanWords(before), cleanWords(after)
	if name = cleanName(name); name == "" || !names {
		before = dangling.ReplaceAllString(before, "")
		return strings.TrimSpace(before + " " + after)
	}
	return strings.TrimSpace(strings.TrimSpace(before+" "+name) + " " + after)
}

// cleanName returns a quoted name as it is spoken, or "" when it must not be.
func cleanName(name string) string {
	name = strings.TrimSpace(name)
	switch {
	case tabNumber.MatchString(name):
		return "tab"
	case name == "", elementRef.MatchString(name), utf8.RuneCountInString(name) > maxName, private(name):
		return ""
	}
	return "“" + name + "”"
}

// cleanWords drops the words that look private. It cleans what is outside the quotes of a title,
// which is fazai's own wording except for a host name, an accessibility action's name and a
// plugin's whole title, and the sentences of an answer.
func cleanWords(s string) string {
	s = coordinates.ReplaceAllString(s, "")
	s = secretField.ReplaceAllString(s, "")
	s = digitGroups.ReplaceAllString(s, "")
	var kept []string
	for _, w := range strings.Fields(s) {
		if !private(w) || date.MatchString(w) {
			kept = append(kept, w)
			continue
		}
		// The end of a sentence stays, or the next one would run into it.
		if n := len(kept); n > 0 && strings.ContainsAny(w[len(w)-1:], ".!?") && !strings.ContainsAny(kept[n-1][len(kept[n-1])-1:], ".!?") {
			kept[n-1] += w[len(w)-1:]
		}
	}
	return strings.Join(kept, " ")
}

// keysTitle is a press_keys title, "Pressing ctrl+c". A key that types a character is dropped
// unless a modifier turns the chord into a shortcut: a password can be typed key by key.
func keysTitle(title string) string {
	const verb = "Pressing"
	chord, ok := strings.CutPrefix(plain(title), verb+" ")
	if !ok {
		return verb
	}
	types := false
	for _, k := range strings.Split(chord, "+") {
		switch {
		case k == "ctrl" || k == "alt" || k == "super":
			return verb + " " + chord
		case utf8.RuneCountInString(k) <= 1:
			types = true
		}
	}
	if types {
		return verb
	}
	return verb + " " + chord
}

// plain makes s one line of printable text.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '⏎', r == '…', r == utf8.RuneError, !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// shortenTitle cuts s to at most n characters, at a word when it can.
func shortenTitle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if r[n] != ' ' {
		if i := strings.LastIndexByte(cut, ' '); i > 0 {
			cut = cut[:i]
		}
	}
	return strings.TrimRight(strings.TrimSpace(cut), ",;:-")
}

var (
	// secretField is a value next to the name of a secret: "password: hunter2", "a senha é hunter2".
	secretField = regexp.MustCompile(`(?i)\b(?:(?:pass(?:word|phrase|code)?|pwd|senha|token|secret|segredo|key|chave|pin|code|código)["']?\s*[:=]|` +
		`(?:password|passphrase|passcode|senha|token|pin)\s+(?:is|é))\s*\S+`)
	digitGroups = regexp.MustCompile(`\b\d{3,4}(?:[ -]\d{3,4}){2,}\b`) // a card or phone number
	date        = regexp.MustCompile(`^\d{1,4}[/.-]\d{1,2}[/.-]\d{1,4}[.,;:!?]*$`)
)

// private reports whether s looks like something nobody should hear: an email address, a web
// address or path, a long number, or a password, key or other long run of letters and digits. It
// errs on the side of silence, since the title is on the screen anyway.
func private(s string) bool {
	if strings.ContainsRune(s, '@') || strings.Contains(s, "://") || strings.HasPrefix(strings.ToLower(s), "www.") || secretField.MatchString(s) {
		return true
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") || strings.Contains(s, `:\`) || strings.Count(s, "/") > 1 {
		return true
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	if digits > 7 { // a card, a phone, an id; also in groups
		return true
	}
	for _, run := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if privateRun(run) {
			return true
		}
	}
	return false
}

// privateRun judges one run of letters and digits. "Windows11" and "H264" are names; "Fy4x9Kq2"
// isn't, and neither is a code of six digits.
func privateRun(run string) bool {
	var n, letters, digits, changes int
	var last bool // the last one was a digit
	for _, r := range run {
		d := unicode.IsDigit(r)
		if n > 0 && d != last {
			changes++
		}
		last = d
		n++
		if d {
			digits++
		} else {
			letters++
		}
	}
	switch {
	case letters == 0:
		return digits >= 6
	case digits == 0:
		return n > 30
	}
	return n >= 16 || n >= 6 && changes >= 2
}
