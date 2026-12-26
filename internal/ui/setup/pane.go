package setup

import (
	"fmt"
	"strconv"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// PaneOptions are what differs between systems on a native Setup window.
type PaneOptions struct {
	// A11y names the accessibility check; "" keeps the model's name.
	A11y copybook.Key
	// Guide and GuideURL are a link shown while a required check fails.
	Guide, GuideURL copybook.Key
	// Link opens a page in the user's browser. Only the user's click calls it.
	Link func(url string)
	// Shortcuts says what each shortcut does, or why it does nothing (failed).
	Shortcuts func() (texts []string, failed []bool)
	// Retry runs with Check again, for what the controller doesn't check.
	Retry func()
	// Changed is called when Lines may say something new.
	Changed func()
}

// Pane is the Setup page as lines of native controls, for a window without GTK. It says the same
// as Page, from the same model and copy. UI thread only.
type Pane struct {
	ctl   core.Controller
	o     PaneOptions
	model *Model // nil until the first Open
	links map[string]string
	keys  string // what shortcuts said last
}

// The controls that do something.
const (
	paneRecheck = "recheck"
	paneGuide   = "guide"
	paneBrowser = "browser/link"
)

// NewPane makes a page that reads nothing before it is opened.
func NewPane(ctl core.Controller, o PaneOptions) *Pane {
	return &Pane{ctl: ctl, o: o, links: map[string]string{
		paneGuide: copybook.Text(o.GuideURL), paneBrowser: copybook.Text(copybook.SetupBrowserGuide),
	}}
}

// Open shows the page. The first one reads the checks from Status; Apply keeps them current.
func (p *Pane) Open() {
	if p.model == nil {
		p.model = NewModel(p.ctl.Status())
	}
	p.changed()
}

// Apply takes an event, as Page.Apply does.
func (p *Pane) Apply(ev core.Event) {
	if p.model == nil {
		return
	}
	switch ev.Kind {
	case core.EvHealth:
		p.model.Apply(ev)
	case core.EvSettings:
		if !p.model.SetAgent(p.ctl.Settings().Agent) && p.shortcuts() == p.keys {
			return
		}
	default:
		return
	}
	p.changed()
}

// shortcuts is everything Shortcuts says, to compare.
func (p *Pane) shortcuts() string {
	if p.o.Shortcuts == nil {
		return ""
	}
	return fmt.Sprint(p.o.Shortcuts())
}

func (p *Pane) changed() {
	p.keys = p.shortcuts()
	if p.o.Changed != nil {
		p.o.Changed()
	}
}

// Click is a button pressed.
func (p *Pane) Click(key string, _ bool) {
	if key == paneRecheck {
		if p.o.Retry != nil {
			p.o.Retry()
		}
		p.ctl.Recheck()
		p.changed()
		return
	}
	if url := p.links[key]; url != "" && p.o.Link != nil {
		p.o.Link(url)
	}
}

// Lines is the page.
func (p *Pane) Lines() []plugins.Line {
	if p.model == nil {
		return nil
	}
	view := p.model.View()
	v := present(view)
	if p.o.A11y != "" {
		v.rows[CheckA11y].title = copybook.Text(p.o.A11y)
	}
	summary := plugins.ToneMuted
	if view.Problems > 0 {
		summary = plugins.ToneBad
	}
	out := []plugins.Line{
		{Items: []plugins.Control{
			{Key: "headline", Kind: plugins.KindTitle, Text: copybook.Text(copybook.SetupIntro), Fill: true},
			{Key: paneRecheck, Kind: plugins.KindButton, Text: copybook.Text(copybook.SetupRecheck)},
		}},
		{Items: []plugins.Control{{Key: "summary", Kind: plugins.KindText, Tone: summary, Text: v.summary, Fill: true}}},
	}
	add := func(l plugins.Line) { out = append(out, l) }
	for i, r := range v.rows {
		add(plugins.Line{Gap: 6, Items: []plugins.Control{{Key: checkKeys[i] + "/rule", Kind: plugins.KindRule, Fill: true}}})
		tone := plugins.ToneMuted
		switch r.mark {
		case markFailed:
			tone = plugins.ToneBad
		case markOptional:
			tone = plugins.ToneWarn
		}
		state := r.markName
		if r.optional {
			state = copybook.Text(copybook.SetupOptional) + " · " + state
		}
		add(plugins.Line{Gap: 6, Items: []plugins.Control{
			{Key: checkKeys[i], Kind: plugins.KindTitle, Text: r.title, Fill: true},
			{Key: checkKeys[i] + "/state", Kind: plugins.KindText, Tone: tone, Text: state},
		}})
		if r.detail != "" {
			add(plugins.Line{Gap: 2, Items: []plugins.Control{{Key: checkKeys[i] + "/detail", Kind: plugins.KindText, Text: r.detail, Fill: true}}})
		}
		if r.link {
			add(plugins.Line{Gap: 2, Items: []plugins.Control{{Key: paneBrowser, Kind: plugins.KindQuiet, Heir: paneRecheck,
				Text: copybook.Text(copybook.SetupBrowserInstall)}}})
		}
	}
	add(plugins.Line{Gap: 6, Items: []plugins.Control{{Key: "end/rule", Kind: plugins.KindRule, Fill: true}}})
	if view.Problems > 0 && p.o.Guide != "" {
		add(plugins.Line{Gap: 6, Items: []plugins.Control{{Key: paneGuide, Kind: plugins.KindQuiet, Heir: paneRecheck, Text: copybook.Text(p.o.Guide)}}})
	}
	if v.doctor != "" {
		add(plugins.Line{Gap: 6, Items: []plugins.Control{{Key: "doctor", Kind: plugins.KindText, Tone: plugins.ToneMuted, Text: v.doctor, Fill: true}}})
	}

	title := func(key string, k copybook.Key) {
		add(plugins.Line{Gap: 16, Items: []plugins.Control{{Key: key, Kind: plugins.KindTitle, Text: copybook.Text(k), Fill: true}}})
	}
	text := func(key string, tone plugins.Tone, s string) {
		add(plugins.Line{Gap: 4, Items: []plugins.Control{{Key: key, Kind: plugins.KindText, Tone: tone, Text: s, Fill: true}}})
	}
	command := func(key string, name, k copybook.Key) {
		add(plugins.Line{Gap: 4, Items: []plugins.Control{{Key: key, Kind: plugins.KindField, ReadOnly: true, Fill: true,
			Name: copybook.Text(name), Text: copybook.Text(k)}}})
	}
	title("keys", copybook.SetupWinKeysTitle)
	if p.o.Shortcuts != nil {
		texts, failed := p.o.Shortcuts()
		for i, s := range texts {
			tone := plugins.TonePlain
			if failed[i] {
				tone = plugins.ToneWarn
			}
			text("keys/"+strconv.Itoa(i), tone, s)
		}
		if len(texts) == 0 {
			text("keys/none", plugins.TonePlain, copybook.Text(copybook.SetupWinKeysNone))
		}
	}
	title("start", copybook.SetupStartupTitle)
	text("start/hint", plugins.TonePlain, copybook.Text(copybook.SetupWinStartHint))
	command("start/folder", copybook.SetupWinStartHint, copybook.SetupWinStartup)
	return out
}

var checkKeys = [numChecks]string{
	CheckClaude: "agent", CheckHex: "hex", CheckTakeover: "takeover", CheckInput: "input",
	CheckCapture: "capture", CheckA11y: "a11y", CheckBrowser: "browser", CheckSpeech: "speech",
}

// What a page of controls can do that this one has none for.

func (p *Pane) Hide()                             {}
func (p *Pane) Close()                            {}
func (p *Pane) TakeFocus() string                 { return "" }
func (p *Pane) Choose(string, int)                {}
func (p *Pane) Slide(string, int)                 {}
func (p *Pane) Type(string, string)               {}
func (p *Pane) Send(string)                       {}
func (p *Pane) Revert(string) bool                { return false }
func (p *Pane) Picks(string) (plugins.Pick, bool) { return plugins.Pick{}, false }
func (p *Pane) Add(string, []string)              {}
func (p *Pane) Refuse(string, string)             {}
