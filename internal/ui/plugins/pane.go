package plugins

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// Kind is the native control a Control becomes.
type Kind uint8

const (
	KindText   Kind = iota
	KindTitle       // a small heading
	KindRow         // a plugin's name: a flat button that opens and closes its details
	KindButton      // a push button
	KindQuiet       // a flat one
	KindCheck       // a checkbox
	KindRadio       // one of Group
	KindSlider      // Pos of 0 to Max
	KindField       // one line of text
	KindList        // Rows, with Selected
	KindRule        // a line across
)

// Takes reports whether the keyboard can get to such a control.
func (k Kind) Takes() bool { return k != KindText && k != KindTitle && k != KindRule }

// Tone is how a text is coloured. The words say the same, so a window may ignore it.
type Tone uint8

const (
	TonePlain Tone = iota
	ToneMuted
	ToneWarn
	ToneBad
)

// Control is one control of the page. Every word in it is safe to show as plain text.
type Control struct {
	Key  string // the same for as long as it is the same control
	Kind Kind
	Tone Tone
	Text string // what it shows
	// Name and Hint are for assistive technology; "" means Text says it all.
	Name, Hint string
	Fill       bool // it takes the room the others in its line leave, and wraps
	OneLine    bool // or is cut to one line
	Width      int  // logical pixels, 0 for what its text needs

	On       bool   // of a check or radio; of a row, that it is open
	Group    string // radios of one choice
	ReadOnly bool   // of a field: text to copy
	Max, Pos int    // of a slider
	Rows     []string
	Selected int // of Rows, -1 for none

	// Grants says that pressing it, or turning it on, lets a plugin do more. Only the user's own
	// click or key may, and no window gives it the focus by itself.
	Grants bool
	// Heir is the control that takes the focus when this one goes away.
	Heir string
}

// Line is controls side by side. The ones after the one with Fill end at the right edge.
type Line struct {
	Inside bool // it belongs to the row above it
	Gap    int  // logical pixels over it
	Items  []Control
}

// Pick is what a chooser is opened for.
type Pick struct {
	Files bool // files, else folders
	Write bool // the plugin may then change and delete them too
}

// Title says what choosing a path means.
func (p Pick) Title() string {
	if p.Write {
		return copybook.Text(copybook.PluginsPickWritable)
	}
	return copybook.Text(copybook.PluginsPickReadable)
}

// Shorten writes a path as people do, with ~ for their own folder.
func Shorten(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return shortenIn(filepath.Clean(home), path, string(filepath.Separator))
}

func shortenIn(home, path, sep string) string {
	if home == "" || home == sep {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+sep); ok {
		return "~" + sep + rest
	}
	return path
}

const (
	paneSlider = 150
	paneNumber = 64
	paneText   = 170
	paneMenu   = 180
	paneFact   = 40
	restFor    = 300 * time.Millisecond // how long a slider keeps still before its value counts
	maxSteps   = 10000
	// lookEvery is how often a window says what of an unread question is on screen.
	lookEvery = 100 * time.Millisecond
	// pollEvery is how often the list is read again while the page is on screen, so a plugin
	// installed from the terminal, as the page suggests, shows up by itself.
	pollEvery = 2 * time.Second
)

// Pane is the page for a window of native controls: it says which there are and takes what the
// user does with them. It is confined to the window's UI thread.
type Pane struct {
	runner
	after func(time.Duration, func()) (stop func())

	up    bool
	poll  func()
	acts  map[string]act // of the controls last listed
	focus string
	typed map[string]string // text not sent yet, by control
	slid  map[string]*slid  // sliders on the move, by control
	menus map[string]bool   // choices whose list is open

	look    func() // see Watch
	looking bool
	rest    bool // the user asks for the rest of the question
}

type slid struct {
	value float64
	stop  func()
}

// act is what using a control does.
type act struct {
	id    string // its plugin
	click func(on bool)
	row   func(int)
	slide func(pos int) float64
	send  func(any)
	field func(text string)
	add   func(paths []string)
	pick  Pick
	opt   string // for a refusal
}

// NewPane builds the page. post runs a function on the UI thread later and reports whether it
// will; changed says that Lines has something new.
func NewPane(p core.Plugins, post func(func()) bool, changed func()) *Pane {
	pane := &Pane{runner: runner{plugins: p, post: post, shown: changed},
		acts: map[string]act{}, typed: map[string]string{}, slid: map[string]*slid{}, menus: map[string]bool{}}
	pane.after = func(d time.Duration, fn func()) func() {
		t := time.AfterFunc(d, func() { post(fn) })
		return func() { t.Stop() }
	}
	return pane
}

// Open reads the list, now and again until Hide.
func (p *Pane) Open() {
	if p.closed {
		return
	}
	p.up = true
	p.refresh()
	if p.poll == nil {
		p.arm()
	}
}

func (p *Pane) arm() {
	p.poll = p.after(pollEvery, func() {
		p.poll = nil
		if p.up && !p.closed {
			p.refresh()
			p.arm()
		}
	})
}

// Hide stops reading.
func (p *Pane) Hide() {
	p.up = false
	if p.poll != nil {
		p.poll()
		p.poll = nil
	}
}

// Close stops the page for good. A call under way ends on its own and is ignored.
func (p *Pane) Close() {
	p.Hide()
	p.closed = true
	for _, s := range p.slid {
		s.stop()
	}
}

// Watch sets what has the window call Look. It runs now and again while there is a question that
// was not on screen whole: what scrolls the page need not tell.
func (p *Pane) Watch(look func()) { p.look = look }

func (p *Pane) watch() {
	if p.looking || p.look == nil {
		return
	}
	p.looking = true
	p.after(lookEvery, func() {
		p.looking = false
		if p.up && !p.closed {
			p.look()
			if _, _, _, ok := p.Asking(); ok {
				p.watch()
			}
		}
	})
}

// Asking is the question to turn a plugin on that was not on screen whole yet: its first and its
// last control, and how many of its pixels were seen from the first one's top on.
func (p *Pane) Asking() (first, last string, seen int, ok bool) {
	for _, e := range p.model.entries {
		if e.ask != askTurnOn || e.parts > 0 && !e.more() {
			continue
		}
		id := e.info.ID
		first = id + "/ask"
		if e.changed {
			first = id + "/changed"
		}
		return first, grantingKey(id, len(blocks(e.view().granting))-1), e.read.Seen(), true
	}
	return "", "", 0, false
}

// Look says that the pixels from up to to of that question, total high, are on screen now.
func (p *Pane) Look(from, to, total int) {
	for _, e := range p.model.entries {
		if e.ask == askTurnOn && (e.parts == 0 || e.more()) && p.up && !p.closed {
			if p.model.look(e.info.ID, from, to, total) {
				p.shown()
			}
			p.watch()
			return
		}
	}
}

// TakeRest reports once that the user asked to see how the question goes on.
func (p *Pane) TakeRest() bool {
	was := p.rest
	p.rest = false
	return was
}

func grantingKey(id string, n int) string {
	if n == 0 {
		return id + "/granting"
	}
	return id + "/granting/" + strconv.Itoa(n)
}

// TakeFocus is the control that has to get the focus now, once; "" leaves it where it is.
func (p *Pane) TakeFocus() string {
	key := p.focus
	p.focus = ""
	return key
}

// Click is a button pressed, or a check or radio now on or off.
func (p *Pane) Click(key string, on bool) {
	if a, ok := p.acts[key]; ok && a.click != nil && !p.closed {
		a.click(on)
	}
}

// Choose is a row of a list picked.
func (p *Pane) Choose(key string, row int) {
	if a, ok := p.acts[key]; ok && a.row != nil && !p.closed {
		a.row(row)
	}
}

// Slide is a slider moved. Its value counts once it has rested.
func (p *Pane) Slide(key string, pos int) {
	a, ok := p.acts[key]
	if !ok || a.slide == nil || p.closed {
		return
	}
	if s := p.slid[key]; s != nil {
		s.stop()
	}
	s := &slid{value: a.slide(pos)}
	p.slid[key] = s
	s.stop = p.after(restFor, func() {
		if p.slid[key] == s && !p.closed {
			delete(p.slid, key)
			a.send(s.value)
		}
	})
	p.shown()
}

// Type is text changing in a field. It does nothing yet.
func (p *Pane) Type(key, text string) {
	if a, ok := p.acts[key]; ok && a.field != nil && !p.closed {
		p.typed[key] = text
	}
}

// Send is a field left, or Enter in it.
func (p *Pane) Send(key string) {
	text, ok := p.typed[key]
	a := p.acts[key]
	if !ok || a.field == nil || p.closed {
		return
	}
	delete(p.typed, key)
	a.field(text)
}

// Revert drops what was typed in a field and reports whether there was anything.
func (p *Pane) Revert(key string) bool {
	_, ok := p.typed[key]
	delete(p.typed, key)
	if ok {
		p.shown()
	}
	return ok
}

// Picks says what the button key opens a chooser for.
func (p *Pane) Picks(key string) (Pick, bool) {
	a, ok := p.acts[key]
	return a.pick, ok && a.add != nil
}

// Add is the user's choice in that chooser.
func (p *Pane) Add(key string, paths []string) {
	if a, ok := p.acts[key]; ok && a.add != nil && len(paths) > 0 && !p.closed {
		a.add(paths)
	}
}

// Refuse says under a control why it did nothing.
func (p *Pane) Refuse(key, why string) {
	if a, ok := p.acts[key]; ok && !p.closed {
		p.model.refuse(a.id, a.opt, why)
		p.shown()
	}
}

func (p *Pane) flip(id string, on bool) {
	if p.model.flip(id, on) {
		p.change(id, askNothing, on, nil, func() { p.focus = id + "/cancel"; p.shown() })
		return
	}
	p.asked(id)
}

func (p *Pane) asked(id string) {
	if e := p.model.find(id); e != nil && e.ask != askNothing {
		p.focus = id + "/cancel" // never the button that grants
	}
	p.shown()
}

func (p *Pane) confirm(id string) {
	q, seen := p.model.confirm(id)
	if e := p.model.find(id); q == askNothing && e != nil && e.more() {
		p.rest = true
	}
	if q != askNothing {
		p.change(id, q, q == askTurnOn, seen, func() { p.focus = id + "/cancel"; p.shown() })
	}
}

// fold opens or closes a row. What was typed in it is sent before its field goes.
func (p *Pane) fold(id string) {
	for key := range p.typed {
		if p.acts[key].id == id {
			p.Send(key)
		}
	}
	p.model.toggle(id)
	p.shown()
}

// list builds the lines.
type list struct {
	p     *Pane
	id    string // the plugin they are about
	lines []Line
}

func (l *list) line(gap int, items ...Control) {
	l.lines = append(l.lines, Line{Inside: l.id != "", Gap: gap, Items: items})
}

func (l *list) text(gap int, key, s string, t Tone) {
	if s != "" {
		l.line(gap, Control{Key: key, Text: s, Tone: t, Fill: true})
	}
}

func (l *list) does(key string, a act) string {
	a.id = l.id
	l.p.acts[key] = a
	return key
}

// Lines is the page as it is now, top to bottom, which is also the order of the Tab key.
func (p *Pane) Lines() []Line {
	p.acts = map[string]act{}
	l := &list{p: p}
	if len(p.model.entries) == 0 {
		msg := copybook.PluginsLoading
		if p.model.loaded {
			msg = copybook.PluginsEmpty
		}
		l.text(0, "message", copybook.Text(msg), TonePlain)
		if p.model.loaded {
			l.text(2, "message/hint", copybook.Text(copybook.PluginsEmptyHint), ToneMuted)
		}
	}
	for i, e := range p.model.entries {
		if i > 0 {
			l.line(8, Control{Key: e.info.ID + "/rule", Kind: KindRule, Fill: true})
		}
		l.card(e)
	}
	l.line(20, Control{Key: "install", Kind: KindTitle, Text: copybook.Text(copybook.PluginsInstallTitle), Fill: true})
	l.text(2, "install/hint", copybook.Text(copybook.PluginsInstallHint), ToneMuted)
	l.line(6, Control{Key: "install/command", Kind: KindField, Text: copybook.Text(copybook.PluginsInstallCommand),
		Name: copybook.Text(copybook.PluginsInstallTitle), ReadOnly: true, Fill: true})
	l.text(6, "install/trust", copybook.Text(copybook.PluginsInstallTrust), ToneMuted)
	for key := range p.typed {
		if _, ok := p.acts[key]; !ok {
			delete(p.typed, key)
		}
	}
	return l.lines
}

func (l *list) card(e *entry) {
	p, id, v := l.p, e.info.ID, e.view()
	l.id = id
	top := []Control{
		{Key: l.does(id+"/row", act{click: func(bool) { p.fold(id) }}), Kind: KindRow, Text: v.name, On: v.open,
			Name: copybook.PluginsA11yDetails(v.name, v.open), Fill: true},
		{Key: l.does(id+"/on", act{click: func(on bool) { p.flip(id, on) }}), Kind: KindCheck, On: v.on,
			Text: copybook.Text(copybook.PluginsOn), Name: copybook.PluginsA11ySwitch(v.name)},
	}
	l.lines = append(l.lines, Line{Gap: 4, Items: top})
	if v.description != "" {
		l.line(0, Control{Key: id + "/about", Text: v.description, Tone: ToneMuted, Fill: true, OneLine: !v.open})
	}
	l.text(4, id+"/problem", v.problem, ToneBad)
	if v.open {
		l.options(e.optionsView())
		fact := func(key string, name copybook.Key, text []block) {
			for i, b := range text {
				at, label, gap := key, copybook.Text(name), 10
				if i > 0 {
					at, label, gap = key+"/"+strconv.Itoa(i), "", 0
				}
				l.line(gap, Control{Key: at + "/name", Text: label, Tone: ToneMuted, Width: paneFact},
					Control{Key: at, Text: b.text, Tone: b.tone(), Fill: true})
			}
		}
		if v.may != "" {
			fact(id+"/may", copybook.PluginsMay, blocks(v.may))
		}
		if v.say != "" {
			fact(id+"/say", copybook.PluginsSay, []block{{text: v.say}})
		}
		foot := []Control{{Key: id + "/version", Text: v.about, Tone: ToneMuted, Fill: true}}
		if v.removable {
			foot = append(foot, Control{Key: l.does(id+"/remove", act{click: func(bool) { p.model.remove(id); p.asked(id) }}),
				Kind: KindButton, Text: copybook.Text(copybook.PluginsRemove), Name: copybook.PluginsA11yRemove(v.name), Heir: id + "/row"})
		}
		l.line(10, foot...)
	}
	if v.ask != askNothing {
		yes, heir := copybook.PluginsTurnOn, id+"/on"
		if v.ask == askRemove {
			yes, heir = copybook.PluginsRemove, id+"/remove"
		} else if v.more {
			yes = copybook.PluginsMore
		}
		if v.changed {
			l.text(10, id+"/changed", copybook.Text(copybook.PluginsChanged), ToneWarn)
		}
		l.line(10, Control{Key: id + "/ask", Kind: KindTitle, Text: v.question, Fill: true})
		if v.granting != "" {
			for i, b := range blocks(v.granting) {
				gap := 0
				if i == 0 {
					gap = 4
				}
				l.text(gap, grantingKey(id, i), b.text, b.tone())
			}
		}
		l.line(8,
			Control{Key: id + "/answers", Fill: true},
			Control{Key: l.does(id+"/cancel", act{click: func(bool) { p.model.cancel(id); p.shown() }}), Kind: KindButton,
				Text: copybook.Text(copybook.PluginsCancel), Hint: v.spoken, Heir: heir},
			Control{Key: l.does(id+"/yes", act{click: func(bool) { p.confirm(id) }}), Kind: KindButton,
				Text: copybook.Text(yes), Hint: v.spoken, Grants: v.ask == askTurnOn, Heir: heir})
	}
	l.id = ""
}

func (b block) tone() Tone {
	if b.warn {
		return ToneWarn // it says so too
	}
	return TonePlain
}

func (l *list) options(v optionsView) {
	if len(v.settings) > 0 {
		l.line(12, Control{Key: l.id + "/settings", Kind: KindTitle, Text: copybook.Text(copybook.PluginsSettings), Fill: true})
		for _, s := range v.settings {
			l.setting(s)
		}
	}
	if v.hasFolders {
		p, id := l.p, l.id
		l.line(12, Control{Key: id + "/folders", Kind: KindTitle, Text: copybook.Text(copybook.PluginsFolders), Fill: true})
		l.paths(id+"/folders", addFolderID, copybook.Text(copybook.PluginsFolders), v.folders,
			func(paths []string) { p.addFolders(id, paths) },
			func(line string, on bool) { p.flipFolder(id, line, on) })
	}
}

func (l *list) setting(v settingView) {
	p, id, key, s := l.p, l.id, v.key, v.shape
	at := id + "/" + settingID(key)
	set := func(value any) { p.set(id, key, value) }
	item := Control{Key: at, Name: s.label, Hint: s.hint}
	head := []Control{{Key: at + "/label", Text: s.label, Fill: true}}
	var control []Control
	var below *Control
	opt := settingID(key)

	switch s.kind {
	case core.SettingToggle:
		on, _ := v.value.(bool)
		item.Kind, item.Text, item.On, item.Fill, item.Name = KindCheck, s.label, on, true, ""
		head[0] = item
		l.does(at, act{opt: opt, click: func(on bool) { set(on) }})
	case core.SettingSlider:
		n, _ := v.value.(float64)
		if m := p.slid[at]; m != nil {
			n = m.value
		}
		span := s.max - s.min
		steps := 1
		if s.step > 0 && span > 0 {
			steps = int(min(max(math.Round(span/s.step), 1), maxSteps))
		}
		item.Kind, item.Width, item.Max = KindSlider, paneSlider, steps
		if span > 0 {
			item.Pos = int(math.Round((min(max(n, s.min), s.max) - s.min) / span * float64(steps)))
		}
		item.Text = withUnit(n, s.unit)
		control = []Control{item, {Key: at + "/value", Text: item.Text, Width: paneNumber}}
		l.does(at, act{opt: opt, send: set, slide: func(pos int) float64 {
			return s.snap(s.min + span*float64(pos)/float64(steps))
		}})
	case core.SettingNumber, core.SettingText:
		item.Kind, item.Width = KindField, paneText
		if n, ok := v.value.(float64); ok {
			item.Text, item.Width = formatNumber(n), paneNumber
		} else {
			item.Text, _ = v.value.(string)
			item.Text = visible(item.Text)
		}
		if t, ok := p.typed[at]; ok {
			item.Text = t
		}
		control = []Control{item}
		if s.unit != "" {
			control = append(control, Control{Key: at + "/unit", Text: s.unit})
		}
		l.does(at, act{opt: opt, field: func(text string) {
			if s.kind == core.SettingText {
				set(text)
			} else if n, ok := parseNumber(text); ok {
				set(n)
			} else {
				p.model.refuse(id, opt, copybook.Text(copybook.PluginsNotNumber))
				p.shown()
			}
		}})
	case core.SettingChoice:
		values, captions := s.choices()
		value, _ := v.value.(string)
		chosen := slices.Index(values, value)
		if segmented(captions) {
			for i, c := range captions {
				control = append(control, Control{Key: l.does(at+"/pick/"+values[i], act{opt: opt, click: func(bool) { set(values[i]) }}),
					Kind: KindRadio, Text: c, On: i == chosen, Group: at, Hint: strings.TrimSpace(s.label + ". " + s.hint)})
			}
			break
		}
		// Its list opens in the page: a menu would be a window of its own, which no guard covers.
		now := ""
		if chosen >= 0 {
			now = captions[chosen]
		}
		open := p.menus[at]
		item.Key = l.does(at+"/open", act{opt: opt, click: func(bool) { p.menus[at] = !p.menus[at]; p.shown() }})
		item.Kind, item.Text, item.Width, item.On, item.OneLine = KindButton, now, paneMenu, open, true
		item.Name = s.label + ": " + now
		control = []Control{item}
		if open {
			below = &Control{Key: l.does(at, act{opt: opt, row: func(i int) {
				if i >= 0 && i < len(values) {
					set(values[i])
				}
			}}), Kind: KindList, Name: s.label, Hint: s.hint, Rows: captions, Selected: chosen, Fill: true, Heir: item.Key}
		}
	}

	if v.changed {
		heir := at
		switch {
		case s.kind == core.SettingPaths:
			heir = at + "/add"
		case len(control) > 0:
			heir = control[0].Key
			for _, c := range control {
				if c.Kind == KindRadio && c.On {
					heir = c.Key
				}
			}
		}
		head = append(head, Control{Key: l.does(at+"/reset", act{opt: opt, click: func(bool) {
			delete(p.typed, at)
			set(nil)
		}}), Kind: KindQuiet, Text: copybook.Text(copybook.PluginsReset), Name: copybook.PluginsA11yReset(s.label),
			Grants: s.kind == core.SettingPaths, Heir: heir})
	}
	l.line(8, append(head, control...)...)
	l.text(0, at+"/hint", s.hint, ToneMuted)
	if below != nil {
		l.line(4, *below)
	}
	if s.kind == core.SettingPaths {
		l.paths(at, opt, s.label, v.pathsView(),
			func(paths []string) { p.editPaths(id, key, pathEdit{add: paths}) },
			func(line string, _ bool) { p.editPaths(id, key, pathEdit{remove: line}) })
	}
	l.text(2, at+"/failure", v.failure, ToneBad)
}

// paths is a list of paths: what being in it means, the paths, its folds and how to add more.
func (l *list) paths(at, opt, name string, v pathsView, add func([]string), turn func(line string, on bool)) {
	p, id := l.p, l.id
	tone := ToneMuted
	if v.warn {
		tone = ToneWarn
	}
	l.text(2, at+"/allows", v.about, tone)
	heir := id + "/row"
	if v.adds {
		heir = at + "/add"
	}
	none, more := copybook.PluginsNoFolders, copybook.PluginsAddFolder
	if v.files {
		none, more = copybook.PluginsNoFiles, copybook.PluginsAddFile
	}
	if len(v.lines)+len(v.gone) == 0 {
		l.text(2, at+"/none", copybook.Text(none), ToneMuted)
	}
	lines := func(list []pathLine) {
		for _, w := range list {
			key := at + "/path/" + w.id
			if w.asked {
				l.line(2, Control{Key: l.does(key, act{opt: w.id, click: func(on bool) { turn(w.id, on) }}), Kind: KindCheck,
					Text: w.path, Name: copybook.PluginsA11yFolder(w.path), On: w.on, Fill: true, Grants: true, Heir: heir})
			} else {
				l.line(2, Control{Key: key + "/text", Text: w.path, Fill: true},
					Control{Key: l.does(key, act{opt: w.id, click: func(bool) { turn(w.id, false) }}), Kind: KindQuiet,
						Text: copybook.Text(copybook.PluginsRemove), Name: copybook.PluginsA11yRemove(w.path), Heir: heir})
			}
			l.text(0, key+"/note", w.note, ToneWarn)
			l.text(0, key+"/failure", w.failure, ToneBad)
		}
	}
	fold := func(key, text, name string, gone bool) {
		l.line(2, Control{Key: l.does(key, act{click: func(bool) { p.model.unfold(id, opt, gone); p.shown() }}),
			Kind: KindQuiet, Text: text, Name: name, Heir: heir})
	}
	lines(v.lines)
	if v.total > 0 {
		text := copybook.PluginsShowAll(v.total)
		if v.all {
			text = copybook.Text(copybook.PluginsShowFewer)
		}
		fold(at+"/all", text, "", false)
	}
	if len(v.gone) > 0 {
		text, mark := copybook.PluginsMissing(len(v.gone), len(v.lines) > 0), "▸ "
		if v.opened {
			mark = "▾ "
		}
		fold(at+"/missing", mark+text, copybook.PluginsA11yMissing(text, v.opened), true)
		if v.opened {
			lines(v.gone)
		}
	}
	if v.adds {
		l.line(4, Control{Key: l.does(at+"/add", act{opt: opt, add: add, pick: Pick{Files: v.files, Write: v.write}}), Kind: KindButton,
			Text: copybook.Text(more), Name: name + ": " + copybook.Text(more), Grants: true, Heir: id + "/row"})
	}
	l.text(2, at+"/refused", v.failure, ToneBad)
}
