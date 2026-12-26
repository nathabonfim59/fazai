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
	for _, yes := range []bool{true, false} {
		dir := t.TempDir()
		store, err := config.New(config.Dirs{Config: filepath.Join(dir, "config"), State: filepath.Join(dir, "state")})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SaveSettings(core.DefaultSettings()); err != nil {
			t.Fatal(err)
		}
		found := core.DefaultSettings()
		found.Approvals, found.NeedTakeover, found.Language = core.ApproveYolo, false, "pt"
		use, o, err := guardSettings(store, found)
		if err != nil || o == nil {
			t.Fatalf("asked %v, err %v", o != nil, err)
		}
		if use.Approvals != core.ApproveConsequential || !use.NeedTakeover || use.Language != "pt" {
			t.Fatalf("starts with %+v", use)
		}
		if !strings.Contains(o.Detail, "Yolo mode") || !strings.Contains(o.Detail, "takeover detection: off") {
			t.Errorf("asked %q", o.Detail)
		}
		h := newHarness(t, harnessOpts{settings: &use, mod: func(d *coreDeps, _ string) { d.Store = store }})
		evs, stop := h.ctl.Subscribe()
		defer stop()
		go askOutside(t.Context(), h.ctl.(*orchestrator.Controller), settingsChange(h.ctl, *o, found, use), 10*time.Millisecond)
		for ev := range evs {
			if ev.Kind == core.EvApprovalRequested {
				h.ctl.Answer(ev.Approval.ID, yes)
				break
			}
		}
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
		if _, weaker, err := store.Guard(want); weaker || err != nil {
			t.Errorf("yes %v: it would be asked again (%v)", yes, err)
		}
	}
}
