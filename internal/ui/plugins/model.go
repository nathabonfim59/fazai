// Package plugins is the Plugins page of the main window: what is installed, what each plugin
// may do and what one can say to it, with a switch and a way to remove it.
package plugins

import (
	"slices"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
)

// question is what a card asks before it acts.
type question int

const (
	askNothing question = iota
	askTurnOn           // with the permissions it would grant
	askRemove
)

// entry is one plugin on the page.
type entry struct {
	info    core.PluginInfo
	open    bool // the row shows its details
	ask     question
	changed bool   // the question came back because the permissions are not the ones shown
	busy    bool   // a change is under way
	want    bool   // while busy: what the switch was set to
	failure string // why the last change didn't happen
	options map[string]*option
}

// model is the page's state, apart from GTK. The page calls it on the GTK main thread only.
type model struct {
	entries []*entry
	loaded  bool
}

func (m *model) find(id string) *entry {
	for _, e := range m.entries {
		if e.info.ID == id {
			return e
		}
	}
	return nil
}

// setInfos takes a new list. A question stays open only while it still describes the plugin:
// permissions that changed under it have to be read again.
func (m *model) setInfos(infos []core.PluginInfo) {
	m.loaded = true
	next := make([]*entry, 0, len(infos))
	for _, info := range infos {
		e := m.find(info.ID)
		if e == nil {
			e = &entry{}
		}
		if e.ask == askTurnOn {
			switch {
			case info.Enabled:
				e.ask, e.changed = askNothing, false
			case !slices.Equal(info.Permissions, e.info.Permissions):
				e.changed = true
			}
		}
		if !equal(e.info, info) && !e.busy {
			e.failure = ""
		}
		e.info = info
		e.prune()
		next = append(next, e)
	}
	m.entries = next
}

func equal(a, b core.PluginInfo) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Version == b.Version && a.Description == b.Description &&
		a.Author == b.Author && a.BuiltIn == b.BuiltIn && a.Enabled == b.Enabled && a.Error == b.Error &&
		slices.Equal(a.Permissions, b.Permissions) && slices.Equal(a.Tools, b.Tools) && slices.Equal(a.Phrases, b.Phrases)
}

// toggle opens or closes a row's details. Others stay as they are, so nothing jumps.
func (m *model) toggle(id string) {
	if e := m.find(id); e != nil {
		e.open = !e.open
	}
}

// flip is the switch: it reports whether to act now. A plugin that asks for permissions gets a
// question first; turning off never does.
func (m *model) flip(id string, on bool) (act bool) {
	e := m.find(id)
	if e == nil || e.busy || on == e.info.Enabled {
		return false
	}
	e.failure = ""
	if on && len(e.info.Permissions) > 0 {
		m.question(e, askTurnOn)
		return false
	}
	e.ask, e.changed = askNothing, false
	e.busy, e.want = true, on
	return true
}

// question opens q on e, closing the one open anywhere else.
func (m *model) question(e *entry, q question) {
	for _, o := range m.entries {
		if !o.busy {
			o.ask, o.changed = askNothing, false
		}
	}
	e.ask = q
}

// remove is the Remove button: it only asks. What came with fazai can't be removed.
func (m *model) remove(id string) {
	if e := m.find(id); e != nil && !e.busy && !e.info.BuiltIn {
		e.failure = ""
		m.question(e, askRemove)
	}
}

func (m *model) cancel(id string) {
	if e := m.find(id); e != nil && !e.busy {
		e.ask, e.changed = askNothing, false
	}
}

// confirm answers the open question with yes. For a turn-on it returns the permissions that were
// on screen, the only ones the answer is for.
func (m *model) confirm(id string) (q question, shown []string) {
	e := m.find(id)
	if e == nil || e.busy || e.ask == askNothing {
		return askNothing, nil
	}
	q = e.ask
	e.busy, e.want = true, q == askTurnOn
	e.ask, e.changed = askNothing, false
	return q, slices.Clone(e.info.Permissions)
}

// done ends a change. infos is the list read after it.
func (m *model) done(id string, r result) {
	if e := m.find(id); e != nil {
		e.busy = false
	}
	m.setInfos(r.infos)
	e := m.find(id)
	if e == nil {
		return
	}
	e.failure = r.failure
	if r.stale && !e.info.Enabled {
		m.question(e, askTurnOn)
		e.changed = true
	}
}

// result is what a change left behind.
type result struct {
	infos   []core.PluginInfo
	failure string
	stale   bool // not done: the permissions weren't the ones agreed to
}

// change runs off the GTK thread. Turning a plugin on grants whatever it asks for at that
// moment, so the list is read again first and compared with what the user saw.
func change(p core.Plugins, id string, q question, on bool, shown []string) result {
	var r result
	var err error
	switch {
	case q == askRemove:
		err = p.Remove(id)
	case on:
		infos := p.List()
		i := slices.IndexFunc(infos, func(i core.PluginInfo) bool { return i.ID == id })
		if i >= 0 && !slices.Equal(infos[i].Permissions, shown) {
			return result{infos: infos, stale: true}
		}
		err = p.SetEnabled(id, true)
	default:
		err = p.SetEnabled(id, false)
	}
	if err != nil {
		r.failure = err.Error()
	}
	r.infos = p.List()
	return r
}

// cardView is one card as it is drawn. It is comparable, so a card is only touched when what it
// shows changed. Every string from a plugin has its hidden characters made visible: the list of
// what it may do must not be able to lie.
type cardView struct {
	name, about string // about: version and where it comes from
	description string
	may, say    string
	problem     string
	open        bool
	on, busy    bool
	removable   bool
	ask         question
	question    string
	granting    string // the permissions under a question to turn on
	changed     bool
}

func (e *entry) view() cardView {
	i := e.info
	name := visible(i.Name)
	if name == "" {
		name = visible(i.ID)
	}
	v := cardView{
		name: name, description: visible(i.Description), open: e.open, on: i.Enabled, busy: e.busy,
		removable: !i.BuiltIn, ask: e.ask, changed: e.changed,
	}
	if e.busy {
		v.on = e.want
	}
	from := copybook.Text(copybook.PluginsBuiltIn)
	if !i.BuiltIn {
		from = copybook.Text(copybook.PluginsUnknownAuthor)
		if a := visible(i.Author); a != "" {
			from = copybook.PluginsBy(a)
		}
	}
	v.about = from
	if i.Version != "" {
		v.about = visible(i.Version) + " · " + from
	}
	v.may = copybook.Text(copybook.PluginsMayNothing)
	if len(i.Permissions) > 0 {
		v.may = lines(i.Permissions)
	}
	v.say = phrases(i.Phrases)
	switch {
	case e.failure != "":
		v.problem = visible(e.failure)
	case i.Enabled && i.Error != "":
		v.problem = copybook.PluginsNotRunning(visible(i.Error))
	}
	switch e.ask {
	case askTurnOn:
		v.question = copybook.PluginsAskTurnOn(name)
		v.granting = v.may
		v.may = "" // it is in the question
	case askRemove:
		v.question = copybook.PluginsAskRemove(name)
	}
	return v
}

func visible(s string) string {
	return layout.VisibleProse(strings.Join(strings.Fields(s), " "))
}

func lines(list []string) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = visible(s)
	}
	return strings.Join(out, "\n")
}

// phrases quotes what one can say.
func phrases(list []string) string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s = visible(s); s != "" {
			out = append(out, "“"+s+"”")
		}
	}
	return strings.Join(out, "   ")
}
