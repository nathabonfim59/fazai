//go:build linux

package plugins

import (
	"slices"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	// restMS is how long a slider keeps still before its value counts as chosen.
	restMS     = 300
	sliderW    = 160
	entryChars = 18
	// menuW and menuChars size a closed menu of choices, menuMaxChars a line of its open list.
	menuW        = 180
	menuChars    = 16
	menuMaxChars = 44
)

// control edits one value. set shows the value v without counting as an edit, and leaves the
// widget alone while the user is in the middle of changing it.
type control interface {
	set(v any)
	focus()
	// name tells assistive technology which setting this is.
	name(label, hint string)
}

func nameWidget(w interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, label, hint string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(label), *coreglib.NewValue(hint)})
}

// newControl builds the control for s. changed runs when the user chose a value; refused when what
// they typed is none.
func newControl(s shape, changed func(any), refused func(string)) (control, gtk.Widgetter) {
	switch s.kind {
	case core.SettingToggle:
		t := newToggle(changed)
		return t, t.sw
	case core.SettingSlider:
		l := newSlider(s, changed)
		return l, l.box
	case core.SettingNumber, core.SettingText:
		e := newField(s, changed, refused)
		return e, e.box
	case core.SettingChoice:
		if _, captions := s.choices(); !segmented(captions) {
			m := newMenu(s, changed)
			return m, m.drop
		}
		o := newSegments(s, changed)
		return o, o.box
	}
	return nil, nil // a type of a newer contract: its label and hint still show
}

// ---- toggle ----

type toggle struct {
	sw      *gtk.Switch
	setting bool
}

func newToggle(changed func(any)) *toggle {
	t := &toggle{sw: gtk.NewSwitch()}
	t.sw.SetVAlign(gtk.AlignCenter)
	t.sw.NotifyProperty("active", func() {
		if !t.setting {
			changed(t.sw.Active())
		}
	})
	return t
}

func (t *toggle) set(v any) {
	if on, ok := v.(bool); ok && on != t.sw.Active() {
		t.setting = true
		t.sw.SetActive(on)
		t.setting = false
	}
}

func (t *toggle) focus()                  { t.sw.GrabFocus() }
func (t *toggle) name(label, hint string) { nameWidget(t.sw, label, hint) }

// ---- slider ----

type slider struct {
	shape   shape
	box     *gtk.Box
	scale   *gtk.Scale
	value   *gtk.Label
	changed func(any)
	rest    coreglib.SourceHandle // set while a chosen value has not been sent
}

func newSlider(s shape, changed func(any)) *slider {
	l := &slider{shape: s, changed: changed}
	l.scale = gtk.NewScaleWithRange(gtk.OrientationHorizontal, s.min, max(s.max, s.min+s.step), max(s.step, 1e-9))
	l.scale.SetDrawValue(false)
	l.scale.SetSizeRequest(sliderW, -1)
	l.scale.SetVAlign(gtk.AlignCenter)
	l.scale.ConnectChangeValue(func(_ gtk.ScrollType, v float64) bool {
		v = s.snap(v)
		l.scale.SetValue(v)
		l.label(v)
		if l.rest != 0 {
			coreglib.SourceRemove(l.rest)
		}
		l.rest = coreglib.TimeoutAdd(restMS, func() bool {
			l.rest = 0
			changed(l.scale.Value())
			return false
		})
		return true
	})
	// The wheel scrolls the page, also when a slider passes under the pointer.
	list := l.scale.ObserveControllers()
	for i := range list.NItems() {
		if sc, ok := list.Item(i).Cast().(*gtk.EventControllerScroll); ok {
			sc.SetPropagationPhase(gtk.PhaseNone)
		}
	}
	l.value = label("", style.ClassRowTitle)
	l.value.AddCSSClass(style.ClassTabular)
	l.value.SetXAlign(1)
	l.value.SetWidthChars(max(len([]rune(withUnit(s.min, s.unit))), len([]rune(withUnit(s.max, s.unit))), 4))
	l.box = gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	l.box.SetVAlign(gtk.AlignCenter)
	l.box.Append(l.scale)
	l.box.Append(l.value)
	return l
}

func (l *slider) label(v float64) {
	text := withUnit(v, l.shape.unit)
	setText(l.value, text)
	l.scale.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyValueText}, []coreglib.Value{*coreglib.NewValue(text)})
}

func (l *slider) set(v any) {
	n, ok := v.(float64)
	// GtkRange has the class "dragging" for as long as the knob is held.
	if !ok || l.rest != 0 || l.scale.HasCSSClass("dragging") {
		return
	}
	if l.scale.Value() != n {
		l.scale.SetValue(n)
	}
	if l.value.Text() != withUnit(n, l.shape.unit) {
		l.label(n)
	}
}

func (l *slider) focus()                  { l.scale.GrabFocus() }
func (l *slider) name(label, hint string) { nameWidget(l.scale, label, hint) }

// ---- number and text ----

type field struct {
	shape   shape
	box     *gtk.Box
	entry   *gtk.Entry
	typed   bool // the text is the user's and was not sent yet
	setting bool
}

func newField(s shape, changed func(any), refused func(string)) *field {
	f := &field{shape: s, entry: gtk.NewEntry()}
	f.entry.SetVAlign(gtk.AlignCenter)
	f.box = gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	f.box.SetVAlign(gtk.AlignCenter)
	f.box.Append(f.entry)
	if s.kind == core.SettingNumber {
		f.entry.SetWidthChars(6)
		f.entry.SetMaxWidthChars(6)
		f.entry.SetInputPurpose(gtk.InputPurposeNumber)
		if s.unit != "" {
			f.box.Append(label(s.unit, style.ClassRowTitle))
		}
	} else {
		f.entry.SetWidthChars(entryChars)
		f.entry.SetMaxWidthChars(entryChars)
	}
	f.entry.ConnectChanged(func() {
		if !f.setting {
			f.typed = true
		}
	})
	done := func() {
		if !f.typed {
			return
		}
		f.typed = false
		text := f.entry.Text()
		if s.kind == core.SettingText {
			changed(text)
		} else if n, ok := parseNumber(text); ok {
			changed(n)
		} else {
			refused(copybook.Text(copybook.PluginsNotNumber))
		}
	}
	f.entry.ConnectActivate(done)
	leave := gtk.NewEventControllerFocus()
	leave.ConnectLeave(done)
	f.entry.AddController(leave)
	return f
}

func (f *field) set(v any) {
	text, ok := v.(string)
	if n, number := v.(float64); number {
		text, ok = formatNumber(n), true
	}
	if !ok || f.typed || f.entry.Text() == text {
		return
	}
	f.setting = true
	f.entry.SetText(text)
	f.setting = false
	f.entry.SetPosition(-1)
}

func (f *field) focus()                  { f.entry.GrabFocus() }
func (f *field) name(label, hint string) { nameWidget(f.entry, label, hint) }

// ---- choice ----

// segments is a choice with all its options side by side.
type segments struct {
	shape   shape
	box     *gtk.Box
	values  []string
	buttons []*gtk.ToggleButton
	setting bool
}

func newSegments(s shape, changed func(any)) *segments {
	values, captions := s.choices()
	c := &segments{shape: s, values: values, box: gtk.NewBox(gtk.OrientationHorizontal, style.Space2)}
	c.box.AddCSSClass(style.ClassSegments)
	c.box.SetVAlign(gtk.AlignCenter)
	for i, caption := range captions {
		b := gtk.NewToggleButton()
		if i > 0 {
			b.SetGroup(c.buttons[0])
		}
		text := gtk.NewLabel(caption) // never cut: segmented keeps the row short, and a long hint wraps
		b.AddCSSClass(style.ClassSegment)
		b.SetChild(text)
		b.ConnectToggled(func() {
			c.paint()
			if b.Active() && !c.setting {
				changed(values[i])
			}
		})
		c.buttons = append(c.buttons, b)
		c.box.Append(b)
	}
	c.paint()
	return c
}

func (c *segments) paint() {
	for _, b := range c.buttons {
		if b.Active() {
			b.AddCSSClass(style.ClassSelected)
		} else {
			b.RemoveCSSClass(style.ClassSelected)
		}
	}
}

func (c *segments) set(v any) {
	want, _ := v.(string)
	i := slices.Index(c.values, want)
	if i < 0 || c.buttons[i].Active() {
		return
	}
	c.setting = true
	c.buttons[i].SetActive(true)
	c.setting = false
}

func (c *segments) focus() {
	for _, b := range c.buttons {
		if b.Active() {
			b.GrabFocus()
		}
	}
}

// name keeps each button's own caption as its name.
func (c *segments) name(label, hint string) {
	_, captions := c.shape.choices()
	for i, b := range c.buttons {
		nameWidget(b, captions[i], strings.TrimSpace(label+". "+hint))
	}
}

// menu is a choice whose options don't fit side by side: one line that opens a list.
type menu struct {
	drop        *gtk.DropDown
	button      *gtk.ToggleButton // the closed control, which takes the focus
	list        *gtk.Popover
	values      []string
	captions    []string
	marks       map[uint]*gtk.Label // the check mark of each line on screen
	label, hint string
	waiting     any // came while the list was open
	setting     bool
}

func newMenu(s shape, changed func(any)) *menu {
	m := &menu{marks: map[uint]*gtk.Label{}}
	m.values, m.captions = s.choices()
	m.drop = gtk.NewDropDown(gtk.NewStringList(m.captions), nil)
	m.drop.SetVAlign(gtk.AlignCenter)
	m.drop.SetSizeRequest(menuW, -1)
	m.drop.SetFactory(&m.closedLine().ListItemFactory)
	m.drop.SetListFactory(&m.openLine().ListItemFactory)
	for w := m.drop.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
		switch w := w.(type) {
		case *gtk.ToggleButton:
			m.button = w
		case *gtk.Popover:
			m.list = w
		}
	}
	if m.list != nil {
		m.list.SetHAlign(gtk.AlignEnd) // a wider list ends where the control does
		// GTK closes the list first and takes the picked line after, so what waited comes later still.
		m.list.ConnectClosed(func() {
			coreglib.IdleAdd(func() {
				if v := m.waiting; v != nil {
					m.set(v)
				}
			})
		})
	}
	m.drop.NotifyProperty("selected", func() {
		m.paint()
		if i := int(m.drop.Selected()); !m.setting && i < len(m.values) {
			m.waiting = nil
			changed(m.values[i])
		}
	})
	return m
}

func menuText(chars int) *gtk.Label {
	l := label("", style.ClassRowTitle)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetMaxWidthChars(chars)
	l.SetHExpand(true)
	return l
}

// caption shows the text of an item, whole in the tooltip when it may be cut.
func caption(l *gtk.Label, item *gtk.ListItem) {
	text := item.Item().Cast().(*gtk.StringObject).String()
	l.SetText(text)
	if len([]rune(text)) <= menuChars {
		text = ""
	}
	l.SetTooltipText(text)
}

func (m *menu) closedLine() *gtk.SignalListItemFactory {
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(func(o *coreglib.Object) { o.Cast().(*gtk.ListItem).SetChild(menuText(menuChars)) })
	f.ConnectBind(func(o *coreglib.Object) {
		item := o.Cast().(*gtk.ListItem)
		caption(item.Child().(*gtk.Label), item)
	})
	return f
}

func (m *menu) openLine() *gtk.SignalListItemFactory {
	longest := 0
	for _, c := range m.captions {
		longest = max(longest, len([]rune(c)))
	}
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(func(o *coreglib.Object) {
		mark := label(copybook.Text(copybook.SettingsSelectedMark), style.ClassRowTitle)
		mark.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateHidden}, []coreglib.Value{*coreglib.NewValue(true)})
		line := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
		line.Append(mark)
		text := menuText(menuMaxChars)
		text.SetWidthChars(min(longest, menuMaxChars)) // a list gives its lines no more than they need
		line.Append(text)
		o.Cast().(*gtk.ListItem).SetChild(line)
	})
	f.ConnectBind(func(o *coreglib.Object) {
		item := o.Cast().(*gtk.ListItem)
		line := item.Child().(*gtk.Box)
		caption(line.LastChild().(*gtk.Label), item)
		m.marks[item.Position()] = line.FirstChild().(*gtk.Label)
		m.paint()
	})
	f.ConnectUnbind(func(o *coreglib.Object) { delete(m.marks, o.Cast().(*gtk.ListItem).Position()) })
	return f
}

// paint marks the chosen line and says it with the setting's name.
func (m *menu) paint() {
	chosen := m.drop.Selected()
	for i, mark := range m.marks {
		if i == chosen {
			mark.SetOpacity(1)
		} else {
			mark.SetOpacity(0)
		}
	}
	if m.button != nil && int(chosen) < len(m.captions) {
		nameWidget(m.button, m.label+": "+m.captions[chosen], m.hint)
	}
}

func (m *menu) set(v any) {
	if m.list != nil && m.list.Visible() {
		m.waiting = v
		return
	}
	m.waiting = nil
	want, _ := v.(string)
	if i := slices.Index(m.values, want); i >= 0 && uint(i) != m.drop.Selected() {
		m.setting = true
		m.drop.SetSelected(uint(i))
		m.setting = false
	}
}

func (m *menu) focus() { m.drop.GrabFocus() }

func (m *menu) name(label, hint string) {
	m.label, m.hint = label, hint
	nameWidget(m.drop, label, hint)
	m.paint()
}
