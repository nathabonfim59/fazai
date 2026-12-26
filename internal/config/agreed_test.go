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
		use, _, got, err := s.Guard(found)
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
}

// Without the copy, or with a damaged one, only the defaults are sure of what keeps the user in
// charge. The agent stays: another one would get the screen of somebody who never chose it.
func TestGuardWithoutACopy(t *testing.T) {
	var s *Store
	start := func(broken string) {
		t.Helper()
		dir := t.TempDir()
		var err error
		if s, err = New(Dirs{Config: filepath.Join(dir, "config"), State: filepath.Join(dir, "state")}); err != nil {
			t.Fatal(err)
		}
		if broken != "" {
			if err := s.SaveSettings(core.DefaultSettings()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.agreedPath().path(), []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	guard := func(name string, found, use, wants core.Settings, doubt Doubt) {
		t.Helper()
		u, w, d, err := s.Guard(found)
		if err != nil || d != doubt || !SameAgreed(u, use) || !SameAgreed(w, wants) || u.Effort != found.Effort {
			t.Errorf("%s: doubt %v, use %+v, wants %+v, err %v", name, d, u, w, err)
		}
	}
	safe := core.DefaultSettings()
	safe.Agent, safe.Model, safe.Effort = core.AgentCodex, "chosen", "high"
	with := func(change func(*core.Settings)) core.Settings { out := safe; change(&out); return out }
	for _, broken := range []string{"", "{", "{}", `{"approvals":"none of them"}`} {
		for name, found := range map[string]core.Settings{
			"yolo":             with(func(s *core.Settings) { s.Approvals = core.ApproveYolo }),
			"without takeover": with(func(s *core.Settings) { s.NeedTakeover = false }),
			"web pages":        with(func(s *core.Settings) { s.AllowHTML = true }),
		} {
			start(broken)
			guard(name, found, safe, found, NeverKept)
			guard(name+", next start", found, safe, found, NeverKept)
			// Another setting is saved before the user answered: settings.json has the safe ones now.
			if err := s.SaveSettings(safe); err != nil {
				t.Fatal(err)
			}
			guard(name+", after a save", safe, safe, found, NeverKept)
			// From the first start on another agent is a change like any other.
			other := found
			other.Agent = core.AgentOpenCode
			guard(name+", another agent", other, safe, other, Changed)
			if err := s.ForgetAsked(); err != nil { // a no
				t.Fatal(err)
			}
			guard(name+", after a no", safe, safe, safe, NoDoubt)
		}
		start(broken)
		guard("only another agent", safe, safe, safe, NoDoubt)
		start(broken)
		strict := with(func(s *core.Settings) { s.Approvals = core.ApproveEverything })
		guard("stricter", strict, strict, strict, NoDoubt)
	}
	start("")
	guard("a new install", core.DefaultSettings(), core.DefaultSettings(), core.DefaultSettings(), NoDoubt)
}

// What the user chooses in fazai meanwhile answers that part alone.
func TestSavingKeepsWhatIsAsked(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Dirs{Config: filepath.Join(dir, "config"), State: filepath.Join(dir, "state")})
	if err != nil {
		t.Fatal(err)
	}
	base := core.DefaultSettings()
	base.Agent = core.AgentClaude
	if err := s.SaveSettings(base); err != nil {
		t.Fatal(err)
	}
	found := base
	found.Approvals, found.NeedTakeover, found.AllowHTML, found.Agent, found.Model = core.ApproveYolo, false, true, core.AgentCodex, "m"
	use, _, doubt, err := s.Guard(found)
	if err != nil || doubt != Changed || use != base {
		t.Fatalf("doubt %v, use %+v, %v", doubt, use, err)
	}
	use.Approvals = core.ApproveEverything
	if err := s.SaveSettings(use); err != nil {
		t.Fatal(err)
	}
	found.Approvals = core.ApproveEverything
	if u, w, d, err := s.Guard(use); err != nil || d != Changed || u != use || w != found {
		t.Errorf("doubt %v, use %+v, wants %+v, %v", d, u, w, err)
	}
	if err := s.SaveSettings(found); err != nil { // a yes
		t.Fatal(err)
	}
	if u, _, d, err := s.Guard(found); err != nil || d != NoDoubt || u != found {
		t.Errorf("after a yes: doubt %v, use %+v, %v", d, u, err)
	}
	if err := s.SaveSettings(base); err != nil {
		t.Fatal(err)
	}
	if _, _, d, err := s.Guard(base); err != nil || d != NoDoubt {
		t.Errorf("an old question came back: %v, %v", d, err)
	}
}
