package winhud

import (
	"errors"
	"log/slog"
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// macPlugins is the plugins window, on the main thread. The page is pluginForm's; this is its
// rowOps on a cocoa.Form, under the rules of macSettings: input fazai injected is dropped before a
// control sees it, a guard hides the window, and each action is checked again when it arrives. One
// that no click or key is behind never lets a plugin do more.
type macPlugins struct {
	h    *HUD
	src  core.Plugins
	busy func() bool

	pane *plugins.Pane
	form *pluginForm
	f    formOps
	ref  *surfaceRef
	win  *macWindow
	up   bool // the user wants it on screen; a guard may hide it meanwhile
	been bool // shown before, so it stays where the user left it

	shown map[int]macRow
	order []int
	open  *macChooser
}

// macRow is what a control last was given.
type macRow struct {
	c    plugins.Control
	text string
	at   pxRect
}

func newMacPlugins(h *HUD, src core.Plugins, ctl core.Controller) *macPlugins {
	return &macPlugins{h: h, src: src, busy: func() bool { return ctl.Status().State.Busy() }, shown: map[int]macRow{}}
}

// present shows the window, or brings it forward.
func (m *macPlugins) present() {
	if err := m.make(); err != nil {
		slog.Warn("winhud: open the plugins window", "err", err)
		return
	}
	m.pane.Open()
	m.up = true
	if err := m.win.bringUp(m.ref); err != nil {
		slog.Warn("winhud: show the plugins window", "err", err)
	}
}

// make builds the window, hidden and under the guards, the first time.
func (m *macPlugins) make() error {
	if m.f != nil {
		return nil
	}
	f, err := m.h.host.newForm(copybook.Text(copybook.PluginsWindowTitle), plugWidth, plugHeight, plugMinWidth, plugMinHeight, cocoa.FormEvents{
		Allow: func(in cocoa.Input) bool { return m.up && !in.Secondary && m.h.fromUser(in.At, in.Own) },
		Click: func(id int, on bool, by cocoa.Action) {
			m.act("use a plugin", by, func(real bool) { m.form.click(id, on, real) })
		},
		// Pick is a row of a list, or a slider's step.
		Pick: func(id, n int, by cocoa.Action) {
			m.act("change a plugin's setting", by, func(real bool) {
				if c, _ := m.form.control(id); c.Kind == plugins.KindSlider {
					m.form.slide(id, n, real)
				} else {
					m.form.pick(id, n, real)
				}
			})
		},
		Edit: m.edit,
		Left: func(id int, by cocoa.Action) {
			m.act("send a plugin's setting", by, func(real bool) { m.form.send(id, real) })
		},
		Key: m.keyed,
		Resized: func() {
			if m.form != nil {
				m.form.sync()
			}
		},
		Close: func() { m.h.later("close the plugins window", m.close) },
		Keyed: func() {},
	})
	if err != nil {
		return err
	}
	win := &macWindow{
		name: "plugins window", shown: m.h.plat.shown, hide: f.Hide, isKey: f.Key,
		show: func(key bool) (bool, int, error) {
			visible, number, err := f.Show(key, !m.been)
			m.been = m.been || visible
			return visible, number, err
		},
	}
	ref, err := m.h.ov.register(roleWindow, win)
	if err != nil {
		f.Close()
		return err
	}
	m.f, m.win, m.ref = f, win, ref
	m.h.wear(f)
	m.pane = plugins.NewPane(m.src, func(fn func()) bool { return m.h.q.post(fn) == nil }, func() { m.form.sync() })
	m.form = newPluginForm(m.pane, m, pluginAccess{open: m.h.ov.inputAllowed, busy: m.busy, gate: m.h.ov.menuGate}, m.choose)
	m.form.sync()
	return nil
}

// act runs an action in the next pass, unless a guard came in between. real is a click or key of
// the user's on the page as it still is: what changed meanwhile isn't what they said yes to.
func (m *macPlugins) act(what string, by cocoa.Action, fn func(real bool)) {
	if m.form == nil {
		return
	}
	gen, version := m.h.ov.inputGeneration(), m.form.version
	ok := m.up && !by.Own && (!by.Real || m.h.fromUser(by.At, by.Own))
	m.h.later(what, func() {
		if m.f == nil {
			return
		}
		if ok && m.up && m.h.ov.inputAllowed() && m.h.ov.inputGeneration() == gen {
			fn(by.Real && m.form.version == version)
		}
		m.form.sync() // a control changes before it reports: a refused one is put back
	})
}

// edit is text changing in a field. It counts at once, so that no update puts the old text back,
// and does nothing by itself.
func (m *macPlugins) edit(id int, text string, by cocoa.Action) {
	if m.form == nil {
		return
	}
	if m.up && !by.Own && (!by.Real || m.h.fromUser(by.At, by.Own)) {
		m.form.typed(id, text)
	}
	m.form.sync()
}

// keyed is Return in a field, which sends it, or Esc, which drops what was typed or closes the
// window.
func (m *macPlugins) keyed(id int, escape bool, by cocoa.Action) {
	m.act("use a key", by, func(real bool) {
		switch {
		case !escape:
			m.form.send(id, real)
		case !m.form.revert(id):
			m.close()
		}
	})
}

// close hides the window. What was typed and not sent is sent first, as when a field is left.
func (m *macPlugins) close() {
	if !m.up {
		return
	}
	if id := m.focused(); id != 0 && m.shown[id].c.Kind == plugins.KindField {
		m.form.send(id, true)
	}
	m.up = false
	m.pane.Hide()
	if err := m.ref.setIntended(false); err != nil {
		slog.Warn("winhud: close the plugins window", "err", err)
	}
}

// free ends it, before the overlay closes.
func (m *macPlugins) free() {
	if m.f == nil {
		return
	}
	if m.open != nil {
		m.open.end()
	}
	m.up = false
	m.pane.Close()
	if err := m.ref.unregister(); err != nil {
		slog.Debug("winhud: unregister the plugins window", "err", err)
	}
	m.h.unwear(m.f)
	m.f.Close()
	m.f, m.form = nil, nil
}

var macRowKinds = map[plugins.Kind]cocoa.ControlKind{
	plugins.KindText: cocoa.ControlText, plugins.KindTitle: cocoa.ControlHeading, plugins.KindRow: cocoa.ControlRow,
	plugins.KindButton: cocoa.ControlButton, plugins.KindQuiet: cocoa.ControlFlat, plugins.KindCheck: cocoa.ControlCheck,
	plugins.KindRadio: cocoa.ControlRadio, plugins.KindSlider: cocoa.ControlSlider, plugins.KindField: cocoa.ControlEdit,
	plugins.KindList: cocoa.ControlList, plugins.KindRule: cocoa.ControlRule,
}

func macRowKind(c plugins.Control) cocoa.ControlKind {
	if c.Kind == plugins.KindField && c.ReadOnly {
		return cocoa.ControlCopy
	}
	return macRowKinds[c.Kind]
}

func (m *macPlugins) add(id int, c plugins.Control) error {
	n := cocoa.Control{ID: id, Kind: macRowKind(c), Body: true, Muted: c.Tone == plugins.ToneMuted, Group: cocoa.LoneRadio}
	switch c.Tone {
	case plugins.ToneWarn:
		n.Tone = cocoa.ToneWarn
	case plugins.ToneBad:
		n.Tone = cocoa.ToneBad
	}
	return m.f.Add(n)
}

func (m *macPlugins) remove(id int) {
	delete(m.shown, id)
	m.warn("take a control away", m.f.Remove(id))
}

func (m *macPlugins) warn(what string, err error) {
	if err != nil {
		slog.Warn("winhud: plugins window", "change", what, "err", err)
	}
}

func (m *macPlugins) set(id int, c plugins.Control, text string) {
	old, known := m.shown[id]
	m.shown[id] = macRow{c, text, old.at}
	switch c.Kind {
	case plugins.KindSlider:
		m.warn("set a slider", m.f.Slide(id, c.Max, c.Pos, text))
	case plugins.KindList:
		var rows []string
		if !known || !slices.Equal(old.c.Rows, c.Rows) {
			rows = append([]string{}, c.Rows...)
		}
		m.warn("fill a list", m.f.SetRows(id, rows, c.Selected))
	default:
		// Always: a check or radio has changed by itself when it reports.
		m.warn("set a control", m.f.Set(id, cocoa.ControlState{
			Text: text, SetText: !known || old.text != text || c.Kind == plugins.KindField, On: c.On && c.Kind != plugins.KindRow,
		}))
	}
	if name := nameOf(c); c.Kind.Takes() && (!known || nameOf(old.c) != name || old.c.Hint != c.Hint) {
		m.warn("name a control", m.f.Describe(id, name, c.Hint))
	}
}

// nameOf is what assistive technology calls a control: without the triangle its text may carry.
func nameOf(c plugins.Control) string {
	if c.Name != "" {
		return c.Name
	}
	return c.Text
}

func (m *macPlugins) arrange(ids []int, at []pxRect, content int) {
	m.warn("lay out", m.f.SetBody(0, float64(content)))
	for i, id := range ids {
		r := m.shown[id]
		if r.at == at[i] {
			continue
		}
		r.at = at[i]
		m.shown[id] = r
		m.warn("place a control", m.f.Place(id, cocoa.Rect{X: float64(at[i].x0), Y: float64(at[i].y0), W: float64(at[i].w()), H: float64(at[i].h())}))
	}
	if !slices.Equal(ids, m.order) {
		m.order = slices.Clone(ids)
		var tab []int
		for _, id := range ids {
			if m.shown[id].c.Kind.Takes() {
				tab = append(tab, id)
			}
		}
		m.warn("order the controls", m.f.Order(tab))
	}
}

func (m *macPlugins) metrics() plugMetrics {
	line, row := m.f.Metrics()
	return plugMetrics{sc: formScale, line: int(line), item: int(row), size: func(k plugins.Kind, text string, width int) (int, int) {
		w, h := m.h.host.measure(macRowKinds[k], text, float64(width))
		return int(w), int(h)
	}}
}

func (m *macPlugins) width() int {
	w, _ := m.f.Size()
	return int(w)
}

func (m *macPlugins) view() (int, int) {
	y, h := m.f.Scroll(-1)
	return int(y), int(h)
}

func (m *macPlugins) scrollTo(offset int) { m.f.Scroll(float64(max(0, offset))) }
func (m *macPlugins) focused() int        { return m.f.Focused() }
func (m *macPlugins) focus(id int)        { m.f.Focus(id) }

// openOps is a cocoa.OpenPanel.
type openOps interface {
	Show() (visible bool, number int, err error)
	Hide() (visible, key bool, err error)
	Close()
	themedWindow
}

// macChooser is the system's file chooser, shown once. What the user does in it is not fazai's to
// check, so every guard cancels it for good, before fazai captures or clicks anything.
type macChooser struct {
	*macWindow
	h     *HUD
	p     openOps
	ref   *surfaceRef
	begun bool
}

func (c *macChooser) setVisible(on bool) error {
	if !on {
		return c.macWindow.setVisible(false)
	}
	if c.begun {
		return nil
	}
	c.begun = true
	return c.macWindow.setVisible(true)
}

// end takes it away, whatever it was doing.
func (c *macChooser) end() {
	if err := errors.Join(c.ref.setIntended(false), c.ref.unregister()); err != nil {
		slog.Debug("winhud: release the file chooser", "err", err)
	}
	c.h.unwear(c.p)
	c.p.Close()
}

func (m *macPlugins) choose(key string, what plugins.Pick) {
	if m.open != nil {
		return
	}
	still, ok := m.form.access.chooser()
	if !ok {
		m.pane.Refuse(key, copybook.Text(copybook.PluginsWait))
		return
	}
	var c *macChooser
	finish := func(paths []string, err error) {
		if m.open != c {
			return
		}
		m.open = nil
		if c != nil {
			c.end()
		}
		if m.form != nil {
			m.form.picked(key, paths, err, still())
		}
	}
	p, err := m.h.host.newOpenPanel(what.Files, what.Title(), copybook.Text(copybook.PluginsAdd), func(paths []string) {
		// Later: AppKit is still inside the panel.
		m.h.later("take the chosen paths", func() { finish(paths, nil) })
	})
	if err != nil {
		finish(nil, err)
		return
	}
	c = &macChooser{h: m.h, p: p, macWindow: &macWindow{
		name: "file chooser", shown: m.h.plat.shown, isKey: func() bool { return false },
		show: func(bool) (bool, int, error) { return p.Show() }, hide: p.Hide,
	}}
	if c.ref, err = m.h.ov.register(roleWindow, c); err != nil {
		p.Close()
		c = nil // never opened
		finish(nil, err)
		return
	}
	m.open = c
	m.h.wear(p)
	if err := c.ref.setIntended(true); err != nil || !c.begun {
		finish(nil, err)
	}
}
