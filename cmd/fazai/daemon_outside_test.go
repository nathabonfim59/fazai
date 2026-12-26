package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/config"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
)

// A settings.json made weaker by hand, or by a command, starts with the old strictness and asks.
func TestWeakenedSettingsAreAsked(t *testing.T) {
	for _, tc := range []struct{ yes, copy, again bool }{
		{true, true, false}, {false, true, false}, {true, false, false}, {false, false, false}, {true, true, true}, {false, true, true}, {true, false, true}, {false, false, true},
	} {
		yes, dir := tc.yes, t.TempDir()
		store, err := config.New(config.Dirs{Config: filepath.Join(dir, "config"), State: filepath.Join(dir, "state")})
		if err != nil {
			t.Fatal(err)
		}
		if tc.copy { // else the settings are from a version that kept none
			if err := store.SaveSettings(core.DefaultSettings()); err != nil {
				t.Fatal(err)
			}
		}
		found := core.DefaultSettings()
		found.Approvals, found.NeedTakeover, found.Language = core.ApproveYolo, false, "pt"
		found.AllowHTML, found.Agent, found.Model = true, core.AgentCodex, "some-model"
		loaded := found
		if tc.again { // fazai was quit without an answer, after another setting was saved
			first, _, _, err := guardSettings(store, found)
			if err != nil {
				t.Fatal(err)
			}
			first.Language = "pt"
			if err := store.SaveSettings(first); err != nil {
				t.Fatal(err)
			}
			if loaded, err = store.LoadSettings(); err != nil {
				t.Fatal(err)
			}
		}
		use, wants, o, err := guardSettings(store, loaded)
		if err != nil || o == nil {
			t.Fatalf("asked %v, err %v", o != nil, err)
		}
		if use.Approvals != core.ApproveConsequential || !use.NeedTakeover || use.Language != "pt" || use.AllowHTML || (use.Agent == core.AgentCodex) == tc.copy || (use.Model == "some-model") == tc.copy || wants != found {
			t.Fatalf("starts with %+v", use)
		}
		if strings.Contains(o.Detail, `Agent: Codex with the model "some-model"`) != tc.copy {
			t.Errorf("with a copy %v the agent is in %q", tc.copy, o.Detail)
		}
		for _, part := range []string{"Yolo mode", "takeover detection: off", "HTML pages"} {
			if !strings.Contains(o.Detail, part) {
				t.Errorf("%q isn't in %q", part, o.Detail)
			}
		}
		if behind := strings.Contains(o.Detail, "not by fazai"); behind != tc.copy || strings.Contains(o.Detail, "Keep it?") == tc.copy {
			t.Errorf("with a copy %v the question is %q", tc.copy, o.Detail)
		}
		h := newHarness(t, harnessOpts{settings: &use, mod: func(d *coreDeps, _ string) { d.Store = store }})
		evs, stop := h.ctl.Subscribe()
		defer stop()
		handled := make(chan struct{})
		go func() {
			defer close(handled)
			askOutside(t.Context(), h.ctl.(*orchestrator.Controller), settingsChange(h.ctl, store, *o, found, use), 10*time.Millisecond)
		}()
		for ev := range evs {
			if ev.Kind == core.EvApprovalRequested {
				h.ctl.Answer(ev.Approval.ID, yes)
				break
			}
		}
		<-handled // settings.json can be right before the answer is
		want := use
		if yes {
			want = found
		}
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			saved, err := store.LoadSettings()
			if err == nil && saved == want && h.ctl.Settings() == want {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("yes %v: settings %+v, saved %+v (%v)", yes, h.ctl.Settings(), saved, err)
			}
		}
		if _, _, doubt, err := store.Guard(want); doubt != config.NoDoubt || err != nil {
			t.Errorf("yes %v: it would be asked again (%v)", yes, err)
		}
	}
}
