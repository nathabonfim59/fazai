package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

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
		use, got, err := s.Guard(found)
		if err != nil || got != weaker || use != want {
			t.Errorf("%s: weaker %v, use %+v, err %v", name, got, use, err)
		}
	}
	yolo, normal := set(core.ApproveYolo, true), set(core.ApproveConsequential, true)
	check("no copy yet", yolo, yolo, false)
	check("the same", yolo, yolo, false)
	check("stricter by hand", normal, normal, false)
	check("weaker by hand", yolo, normal, true)
	check("weaker again", yolo, normal, true)
	check("without takeover", set(core.ApproveConsequential, false), normal, true)
	check("both", set(core.ApproveNothing, false), normal, true)
	check("stricter approvals, no takeover", set(core.ApproveEverything, false), set(core.ApproveEverything, true), true)
	if err := s.SaveSettings(yolo); err != nil { // the user's own choice
		t.Fatal(err)
	}
	check("chosen in the window", yolo, yolo, false)
	if err := os.WriteFile(filepath.Join(dir, "state", agreedFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("a damaged copy", yolo, normal, true)
}
