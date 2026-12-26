package winhud

import (
	"log/slog"
	"slices"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// The plugins window apart from the system: plugins.Pane says what is on the page, this keeps the
// native controls in line with it and says what may use them. Windows and macOS add only the
// controls themselves (rowOps).

// rowOps is a window's scrolled column of native controls, on its UI thread. Ids are above 0.
type rowOps interface {
	add(id int, c plugins.Control) error
	// remove takes a control away without telling anybody.
	remove(id int)
	// set has a control show c, with text in place of c.Text. What is the same already isn't
	// touched, nor is a slider the user holds.
	set(id int, c plugins.Control, text string)
	// arrange puts the controls at at, in ids' order for the Tab key.
	arrange(ids []int, at []pxRect, content int)
	metrics() plugMetrics
	// width is the column's; view is how much of its height shows, from offset on.
	width() int
	view() (offset, height int)
	scrollTo(offset int)
	// focused is the control with the keyboard, 0 for none.
	focused() int
	focus(id int)
}

// pluginAccess is what may use the controls. Nothing fazai does itself may: input it injects
// never gets here (see guardVisible and cocoa's Form), and this holds for the rest.
type pluginAccess struct {
	// open reports that no input of fazai's can be under way.
	open func() bool
	// busy reports a turn: the agent may act.
	busy func() bool
	// gate is overlay.menuGate.
	gate func() (generation uint64, open bool)
}

// may reports whether an action counts. real is a click or key of the user's in the window;
// without one it was assistive technology, or a program acting like it. That counts only while
// the agent can't act, and never lets a plugin do more.
func (a pluginAccess) may(real, grants bool) bool {
	return a.open() && (real || (!grants && !a.busy()))
}

// chooser reports whether a file chooser may open now, and afterwards whether its answer counts.
// The chooser belongs to the system, so no guard filters what gets into it: it is only open
// while the agent can't act, and what was picked is dropped when that changed.
func (a pluginAccess) chooser() (still func() bool, ok bool) {
	was, open := a.gate()
	if !open || a.busy() {
		return nil, false
	}
	return func() bool {
		now, open := a.gate()
		return open && now == was && !a.busy()
	}, true
}

// pluginForm is the page in one window.
type pluginForm struct {
	pane   *plugins.Pane
	ops    rowOps
	access pluginAccess
	// choose opens the system's chooser for the button key.
	choose func(key string, what plugins.Pick)

	ids  map[string]int
	keys map[int]string
	last int // the last id given

	now     []plugins.Control
	at      []pxRect
	version uint64 // moves when anything on the page changes
	busy    bool
	again   bool
}

func newPluginForm(pane *plugins.Pane, ops rowOps, a pluginAccess, choose func(string, plugins.Pick)) *pluginForm {
	return &pluginForm{pane: pane, ops: ops, access: a, choose: choose, ids: map[string]int{}, keys: map[int]string{}}
}

func (f *pluginForm) control(id int) (plugins.Control, bool) {
	key := f.keys[id]
	i := slices.IndexFunc(f.now, func(c plugins.Control) bool { return c.Key == key })
	if key == "" || i < 0 {
		return plugins.Control{}, false
	}
	return f.now[i], true
}

// sync brings the controls in line with the page. It is safe to call from anywhere on the UI
// thread, also while it runs.
func (f *pluginForm) sync() {
	if f.busy {
		f.again = true
		return
	}
	f.busy = true
	defer func() { f.busy = false }()
	for f.again = true; f.again; {
		f.again = false
		f.syncOnce()
	}
}

// same reports whether a control can go on as c.
func same(old, c plugins.Control) bool {
	return old.Kind == c.Kind && old.ReadOnly == c.ReadOnly && old.Group == c.Group && old.Tone == c.Tone
}

func (f *pluginForm) syncOnce() {
	lines := f.pane.Lines()
	var next []plugins.Control
	for _, l := range lines {
		next = append(next, l.Items...)
	}
	index := make(map[string]int, len(next))
	for i, c := range next {
		index[c.Key] = i
	}
	had := f.keys[f.ops.focused()]
	want := f.pane.TakeFocus()
	if _, ok := index[had]; had != "" && !ok && want == "" {
		want = heir(f.now, had, next, index)
	}
	anchor, below := f.anchor(index)

	for _, c := range f.now {
		i, ok := index[c.Key]
		if ok && same(c, next[i]) {
			continue
		}
		if ok && c.Key == had && want == "" {
			want = had
		}
		id := f.ids[c.Key]
		f.ops.remove(id)
		delete(f.ids, c.Key)
		delete(f.keys, id)
	}
	placed, content := layoutLines(lines, f.ops.width(), f.ops.metrics())
	fresh := !slices.EqualFunc(f.now, next, func(a, b plugins.Control) bool { return a.Key == b.Key })
	if !slices.EqualFunc(f.now, next, equalControls) {
		f.version++
	}
	ids, at := make([]int, len(next)), make([]pxRect, len(next))
	for i, c := range next {
		id := f.ids[c.Key]
		if id == 0 {
			f.last++
			id = f.last
			if err := f.ops.add(id, c); err != nil {
				slog.Warn("winhud: add to the plugins window", "err", err)
			}
			f.ids[c.Key], f.keys[id], fresh = id, c.Key, true
		}
		f.ops.set(id, c, placed[i].text)
		ids[i], at[i] = id, placed[i].r
	}
	if fresh || !slices.Equal(at, f.at) {
		f.ops.arrange(ids, at, content)
	}
	f.now, f.at = next, at
	if anchor != "" {
		if offset, _ := f.ops.view(); offset != at[index[anchor]].y0+below {
			f.ops.scrollTo(at[index[anchor]].y0 + below)
		}
	}
	if want != "" {
		f.focus(want)
	}
}

func equalControls(a, b plugins.Control) bool {
	rows := slices.Equal(a.Rows, b.Rows)
	a.Rows, b.Rows = nil, nil
	return rows && a.Key == b.Key && a.Kind == b.Kind && a.Text == b.Text && a.On == b.On && a.Pos == b.Pos &&
		a.Selected == b.Selected && a.Name == b.Name && a.Tone == b.Tone
}

// anchor is the first control in view that stays, and where the view starts from its top, so
// that what comes or goes above moves nothing the user looks at. "" is the top of the page.
func (f *pluginForm) anchor(next map[string]int) (key string, below int) {
	offset, _ := f.ops.view()
	if offset <= 0 {
		return "", 0
	}
	for i, c := range f.now {
		if _, ok := next[c.Key]; ok && f.at[i].y1 > offset {
			return c.Key, offset - f.at[i].y0
		}
	}
	return "", 0
}

// heir is the control that takes the focus of had, which goes away: the one it names, else the
// nearest that stays. Never one that lets a plugin do more.
func heir(old []plugins.Control, had string, next []plugins.Control, index map[string]int) string {
	at := slices.IndexFunc(old, func(c plugins.Control) bool { return c.Key == had })
	if at < 0 {
		return ""
	}
	if i, ok := index[old[at].Heir]; ok && next[i].Kind.Takes() {
		return next[i].Key
	}
	for d := 1; d < len(old); d++ {
		for _, i := range []int{at + d, at - d} {
			if i < 0 || i >= len(old) {
				continue
			}
			if j, ok := index[old[i].Key]; ok && next[j].Kind.Takes() && !next[j].Grants {
				return next[j].Key
			}
		}
	}
	return ""
}

// focus gives a control the keyboard and brings it into view. Of a choice that is the option
// chosen: Windows takes the focus on another for a choice.
func (f *pluginForm) focus(key string) {
	i := slices.IndexFunc(f.now, func(c plugins.Control) bool { return c.Key == key })
	if i < 0 {
		return
	}
	if c := f.now[i]; c.Kind == plugins.KindRadio && !c.On {
		if j := slices.IndexFunc(f.now, func(o plugins.Control) bool { return o.Group == c.Group && o.Kind == c.Kind && o.On }); j >= 0 {
			i = j
		}
	}
	id := f.ids[f.now[i].Key]
	f.ops.focus(id)
	f.reveal(id)
}

// reveal scrolls a control into view.
func (f *pluginForm) reveal(id int) {
	i := slices.IndexFunc(f.now, func(c plugins.Control) bool { return c.Key == f.keys[id] })
	if i < 0 {
		return
	}
	offset, height := f.ops.view()
	if to := reveal(offset, height, f.at[i]); to != offset {
		f.ops.scrollTo(to)
	}
}

// click is a button pressed, or a check or radio turned on or off. A control has changed by then,
// so a refused one is put back.
func (f *pluginForm) click(id int, on, real bool) {
	c, ok := f.control(id)
	if ok && f.access.may(real, c.Grants && (on || c.Kind != plugins.KindCheck)) {
		if what, picks := f.pane.Picks(c.Key); picks {
			f.choose(c.Key, what)
		} else {
			f.pane.Click(c.Key, on)
		}
	}
	f.sync()
}

func (f *pluginForm) slide(id, pos int, real bool) {
	if c, ok := f.control(id); ok && c.Pos != pos && f.access.may(real, false) {
		f.pane.Slide(c.Key, pos)
	}
	f.sync()
}

func (f *pluginForm) pick(id, row int, real bool) {
	if c, ok := f.control(id); ok && c.Selected != row && f.access.may(real, false) {
		f.pane.Choose(c.Key, row)
	}
	f.sync()
}

// typed is text changing in a field, which does nothing by itself.
func (f *pluginForm) typed(id int, text string) {
	if c, ok := f.control(id); ok && f.access.open() {
		f.pane.Type(c.Key, text)
	}
}

// send is a field left, or Enter in it.
func (f *pluginForm) send(id int, real bool) {
	if c, ok := f.control(id); ok && f.access.may(real, false) {
		f.pane.Send(c.Key)
	}
	f.sync()
}

// revert drops what was typed in a field and reports whether there was anything.
func (f *pluginForm) revert(id int) bool { return f.pane.Revert(f.keys[id]) }

// picked is the chooser's answer.
func (f *pluginForm) picked(key string, paths []string, err error, counts bool) {
	switch {
	case err != nil:
		slog.Warn("winhud: choose for a plugin", "err", err)
		f.pane.Refuse(key, chooserFailed())
	case counts:
		short := make([]string, len(paths))
		for i, p := range paths {
			short[i] = plugins.Shorten(p)
		}
		f.pane.Add(key, short)
	}
	f.sync()
}

func chooserFailed() string { return copybook.Text(copybook.PluginsChooserFailed) }
