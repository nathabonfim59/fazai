package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Every setting either needs the user's yes when the file changed, or has a reason why not. A new one
// fails here until somebody decided.
func TestEverySettingIsGuardedOrFree(t *testing.T) {
	free := map[string]string{
		"Effort":         "how long the same model thinks; it costs quota, and gives nobody anything",
		"ContinueWithin": "whether a follow-up keeps the conversation, which stays with the same agent",
		"Language":       "a hint for dictation",
		"ShowOverlay":    "the rings on screen show clicks; questions, the capsule and takeover don't depend on them",
		"HUDEdge":        "where the capsule sits; it is on screen either way",
		"SpeakReplies":   "read aloud on this computer; the user hears that it is on",
		"SpeakSteps":     "as SpeakReplies; details and secrets are never read",
		"SpeakEngine":    "both work on this computer only",
		"SpeakVoiceEN":   "a voice that is already installed",
		"SpeakVoicePT":   "as SpeakVoiceEN",
		"SpeakSpeed":     "sound only",
		"SpeakVolume":    "sound only",
		"Theme":          "looks only; the capsule is always dark",
		"TalkShortcut":   "the user still has to press it, and sees that fazai listens",
		"TypeShortcut":   "it opens an empty entry",
	}
	typ := reflect.TypeFor[core.Settings]()
	for i := range typ.NumField() {
		f := typ.Field(i)
		a, b := core.DefaultSettings(), core.DefaultSettings()
		switch v := reflect.ValueOf(&b).Elem().Field(i); v.Kind() {
		case reflect.Bool:
			v.SetBool(!v.Bool())
		case reflect.String:
			v.SetString("other")
		default:
			v.SetInt(v.Int() + 1)
		}
		guarded := !SameAgreed(a, b)
		if guarded == (free[f.Name] != "") {
			t.Errorf("%s: guarded %v, reason to be free %q", f.Name, guarded, free[f.Name])
		}
		if guarded && !SameAgreed(TakeAgreed(a, b), b) {
			t.Errorf("%s isn't taken over", f.Name)
		}
	}
}

func TestGuard(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Dirs{Config: filepath.Join(dir, "config"), State: filepath.Join(dir, "state")})
	if err != nil {
		t.Fatal(err)
	}
	set := func(mode core.ApprovalMode, takeover bool) core.Settings {
		out := core.DefaultSettings()
		out.Approvals, out.NeedTakeover, out.Language = mode, takeover, "pt"
		return out
	}
	check := func(name string, found, want core.Settings, weaker bool) {
		t.Helper()
		doubt := NoDoubt
		if weaker {
			doubt = Changed
		}
		use, got, err := s.Guard(found)
		if err != nil || got != doubt || use != want {
			t.Errorf("%s: doubt %v, use %+v, err %v", name, got, use, err)
		}
	}
	yolo, normal := set(core.ApproveYolo, true), set(core.ApproveConsequential, true)
	if err := s.SaveSettings(yolo); err != nil {
		t.Fatal(err)
	}
	check("the same", yolo, yolo, false)
	check("stricter by hand", normal, normal, false)
	check("weaker by hand", yolo, normal, true)
	check("weaker again", yolo, normal, true)
	check("without takeover", set(core.ApproveConsequential, false), normal, true)
	check("both", set(core.ApproveNothing, false), normal, true)
	check("stricter approvals, no takeover", set(core.ApproveEverything, false), set(core.ApproveEverything, true), true)
	pages := normal
	pages.AllowHTML = true
	check("web pages", pages, normal, true)
	other := normal
	other.Agent, other.Model = core.AgentOpenCode, "elsewhere/model"
	named := normal
	named.Agent = core.AgentClaude // what "" means
	check("another agent", other, named, true)
	other.Agent = core.AgentClaude
	check("another model", other, named, true)
	check("the default by its name", named, named, false)
	if err := s.SaveSettings(yolo); err != nil { // the user's own choice
		t.Fatal(err)
	}
	check("chosen in the window", yolo, yolo, false)
	long := yolo
	long.Model = strings.Repeat("&", 512) // the longest allowed, and JSON writes each as six bytes
	if err := s.SaveSettings(long); err != nil {
		t.Fatal(err)
	}
	check("a long model", long, long, false)
	if err := os.WriteFile(filepath.Join(dir, "state", agreedFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("a damaged copy", yolo, normal, true)
}

// Without the copy only the defaults are sure: what is weaker is asked about, at every start until
// there is an answer.
func TestGuardWithoutACopy(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Dirs{Config: filepath.Join(dir, "config"), State: filepath.Join(dir, "state")})
	if err != nil {
		t.Fatal(err)
	}
	copied := func() bool { _, err := os.Stat(s.agreedPath().path()); return err == nil }
	safe := core.DefaultSettings()
	safe.Agent = core.AgentClaude // what "" means
	for name, change := range map[string]func(*core.Settings){
		"yolo":             func(s *core.Settings) { s.Approvals = core.ApproveYolo },
		"without takeover": func(s *core.Settings) { s.NeedTakeover = false },
		"web pages":        func(s *core.Settings) { s.AllowHTML = true },
		"another agent":    func(s *core.Settings) { s.Agent = core.AgentCodex },
		"another model":    func(s *core.Settings) { s.Model = "other" },
	} {
		found := core.DefaultSettings()
		change(&found)
		for range 2 {
			if use, doubt, err := s.Guard(found); err != nil || doubt != NeverKept || !SameAgreed(use, safe) || copied() {
				t.Errorf("%s: doubt %v, use %+v, copy made %v, err %v", name, doubt, use, copied(), err)
			}
		}
	}
	strict := core.DefaultSettings()
	strict.Approvals = core.ApproveEverything
	for name, found := range map[string]core.Settings{"a new install": core.DefaultSettings(), "stricter": strict} {
		if use, doubt, err := s.Guard(found); err != nil || doubt != NoDoubt || use != found || !copied() {
			t.Errorf("%s: doubt %v, use %+v, copy made %v, err %v", name, doubt, use, copied(), err)
		}
		if err := os.Remove(s.agreedPath().path()); err != nil {
			t.Fatal(err)
		}
	}
	// A deleted copy doesn't let a changed file through.
	if err := s.SaveSettings(strict); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.agreedPath().path()); err != nil {
		t.Fatal(err)
	}
	yolo := strict
	yolo.Approvals = core.ApproveYolo
	if use, doubt, err := s.Guard(yolo); err != nil || doubt != NeverKept || use.Approvals != core.ApproveConsequential {
		t.Errorf("a deleted copy: doubt %v, use %+v, err %v", doubt, use, err)
	}
}
