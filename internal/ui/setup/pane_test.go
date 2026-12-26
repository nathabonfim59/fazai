package setup

import (
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

type paneCtl struct {
	core.Controller
	st       core.Status
	rechecks int
}

func (c *paneCtl) Status() core.Status     { return c.st }
func (c *paneCtl) Settings() core.Settings { return c.st.Settings }
func (c *paneCtl) Recheck()                { c.rechecks++ }

type paneRig struct {
	*Pane
	ctl     *paneCtl
	links   []string
	retries int
	changes int
	taken   bool
	keys    []string
}

func newPaneRig(h core.Health) *paneRig {
	r := &paneRig{keys: []string{"to talk", "the shortcut"}, ctl: &paneCtl{st: core.Status{Health: h}}}
	r.Pane = NewPane(r.ctl, PaneOptions{
		A11y: copybook.SetupCheckWinA11y, Guide: copybook.SetupWinGuide, GuideURL: copybook.SetupWinGuideURL,
		Link:      func(u string) { r.links = append(r.links, u) },
		Shortcuts: func() ([]string, []bool) { return r.keys, []bool{false, r.taken} },
		Retry:     func() { r.retries++ },
		Changed:   func() { r.changes++ },
	})
	return r
}

func (r *paneRig) at(key string) (plugins.Control, bool) {
	for _, l := range r.Lines() {
		if i := slices.IndexFunc(l.Items, func(c plugins.Control) bool { return c.Key == key }); i >= 0 {
			return l.Items[i], true
		}
	}
	return plugins.Control{}, false
}

func TestPaneShowsTheChecks(t *testing.T) {
	r := newPaneRig(core.Health{Claude: "Claude Code isn't logged in. Run claude.", Browser: "Browser extension is not connected"})
	if r.Lines() != nil {
		t.Error("a page never opened says something")
	}
	r.Apply(core.Event{Kind: core.EvHealth, Health: &core.Health{}})
	r.Open()
	seen := map[string]bool{}
	for _, l := range r.Lines() {
		for _, c := range l.Items {
			if seen[c.Key] || c.Key == "" {
				t.Errorf("key %q is there twice or empty", c.Key)
			}
			seen[c.Key] = true
			if c.Kind.Takes() && c.Text == "" && c.Name == "" {
				t.Errorf("%q has no accessible name", c.Key)
			}
			if strings.Contains(c.Text, "niri") || strings.Contains(c.Text, "systemctl") {
				t.Errorf("%q is Linux's: %q", c.Key, c.Text)
			}
		}
	}
	for key, want := range map[string]string{
		"summary": "1 problem to fix", "agent": "Claude Code", "agent/state": "Not working",
		"agent/detail": "Claude Code isn't logged in. Run claude.", "hex/state": "Working", "a11y": "UI Automation",
		"browser/state": "Optional · Not working", "browser/detail": "Browser extension is not connected",
		"doctor": "Run fazai doctor for diagnostics.", "keys/0": "to talk", "keys/1": "the shortcut",
	} {
		if c, ok := r.at(key); !ok || c.Text != want {
			t.Errorf("%s: %q, want %q", key, c.Text, want)
		}
	}
	if _, ok := r.at("hex/detail"); ok {
		t.Error("a check that works has a detail")
	}
	r.Click(paneBrowser, false)
	r.Click(paneGuide, false)
	r.Click("agent", false)
	if want := []string{copybook.Text(copybook.SetupBrowserGuide), copybook.Text(copybook.SetupWinGuideURL)}; !slices.Equal(r.links, want) {
		t.Errorf("opened %q", r.links)
	}
	r.taken = true
	if c, _ := r.at("keys/1"); c.Tone != plugins.ToneWarn {
		t.Error("a taken shortcut looks like any text")
	}
	r.keys = nil
	if c, _ := r.at("keys/none"); c.Text == "" {
		t.Error("nothing says that there are no shortcuts")
	}
}

func TestPaneFollowsTheChecks(t *testing.T) {
	r := newPaneRig(core.Health{Claude: "not logged in", Browser: "not connected"})
	r.Open()
	r.Click(paneRecheck, false)
	if r.ctl.rechecks != 1 || r.retries != 1 {
		t.Errorf("check again: %d rechecks, %d retries", r.ctl.rechecks, r.retries)
	}
	was := r.changes
	r.Apply(core.Event{Kind: core.EvHealth, Health: &core.Health{}})
	if c, _ := r.at("summary"); c.Text != copybook.Text(copybook.SetupHealthy) || r.changes != was+1 {
		t.Errorf("after the fix: %q, %d changes", c.Text, r.changes-was)
	}
	for _, key := range []string{paneBrowser, paneGuide, "doctor", "agent/detail"} {
		if _, ok := r.at(key); ok {
			t.Errorf("%s stays with nothing to fix", key)
		}
	}
	// The report was the old agent's: the new one isn't said to work.
	r.ctl.st.Settings.Agent = core.AgentCodex
	r.Apply(core.Event{Kind: core.EvSettings})
	if c, _ := r.at("agent/state"); c.Text != copybook.Text(copybook.SetupMarkUnchecked) {
		t.Errorf("a new agent is %q", c.Text)
	}
	if c, _ := r.at("summary"); c.Text != copybook.Text(copybook.SetupChecking) {
		t.Errorf("summary %q", c.Text)
	}
	was = r.changes
	r.Apply(core.Event{Kind: core.EvSettings})
	r.Apply(core.Event{Kind: core.EvLevel})
	if r.changes != was {
		t.Error("an event that changes nothing redraws the page")
	}
}
