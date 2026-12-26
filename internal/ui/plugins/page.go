//go:build linux

package plugins

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Page is confined to the GTK main thread.
type Page struct {
	runner
	choose  Chooser
	showing bool // show is at work
	again   bool // and was asked for once more meanwhile
	poll    coreglib.SourceHandle

	root    *gtk.Box
	cards   *gtk.Box
	byID    map[string]*card
	order   []string
	message *gtk.Box
	msg     *gtk.Label
	msgHint *gtk.Label
	command *gtk.Label
}

// New builds the page. post is the window's main-loop dispatch. choose lets the user pick paths;
// nil is the desktop's own dialog.
func New(p core.Plugins, post func(func()) bool, choose Chooser) *Page {
	if choose == nil {
		choose = DesktopChooser
	}
	pg := &Page{runner: runner{plugins: p, post: post}, choose: choose, byID: make(map[string]*card)}
	pg.shown = pg.show
	pg.build()
	return pg
}

// Root is the page's widget for the window's content panel.
func (p *Page) Root() gtk.Widgetter { return p.root }

// Open reads the list again.
func (p *Page) Open() { p.refresh() }

// Apply does nothing: no controller event is about plugins.
func (p *Page) Apply(core.Event) {}

// Close stops the page for good. A call under way ends on its own and is ignored.
func (p *Page) Close() {
	p.closed = true
	p.stopPolling()
}

func (p *Page) startPolling() {
	if p.closed || p.poll != 0 {
		return
	}
	p.refresh()
	p.poll = coreglib.TimeoutAdd(uint(pollEvery.Milliseconds()), func() bool {
		p.refresh()
		return true
	})
}

func (p *Page) stopPolling() {
	if p.poll != 0 {
		coreglib.SourceRemove(p.poll)
		p.poll = 0
	}
}

// window is the one the page is in, nil when it is in none.
func (p *Page) window() *gtk.Window {
	root := p.root.Root()
	if root == nil {
		return nil
	}
	switch w := root.Cast().(type) {
	case *gtk.ApplicationWindow:
		return &w.Window
	case *gtk.Window:
		return w
	}
	return nil
}

func (p *Page) change(id string, q question, on bool, seen []string) {
	p.runner.change(id, q, on, seen, func() {
		if c := p.byID[id]; c != nil {
			c.cancel.GrabFocus()
		}
	})
}

func (p *Page) flip(id string, on bool) {
	if p.closed {
		return
	}
	if p.model.flip(id, on) {
		p.change(id, askNothing, on, nil)
		return
	}
	p.show()
	if c := p.byID[id]; c != nil && c.shown.ask != askNothing {
		c.cancel.GrabFocus() // never the button that grants
	}
}

func (p *Page) toggle(id string) {
	if p.closed {
		return
	}
	p.model.toggle(id)
	p.show()
}

func (p *Page) remove(id string) {
	if p.closed {
		return
	}
	p.model.remove(id)
	p.show()
	if c := p.byID[id]; c != nil && c.shown.ask != askNothing {
		c.cancel.GrabFocus()
	}
}

func (p *Page) cancel(id string) {
	if p.closed {
		return
	}
	c := p.byID[id]
	asked := askNothing
	if c != nil {
		asked = c.shown.ask
		c.leaveQuestion(asked)
	}
	p.model.cancel(id)
	p.show()
}

func (p *Page) confirm(id string) {
	if p.closed {
		return
	}
	q, shown := p.model.confirm(id)
	if q == askNothing {
		return
	}
	if c := p.byID[id]; c != nil {
		c.leaveQuestion(q)
	}
	p.change(id, q, q == askTurnOn, shown)
}

// show brings the cards in line with the model. Taking away a field that is being typed in sends
// what was typed, which comes back here.
func (p *Page) show() {
	if p.showing {
		p.again = true
		return
	}
	p.showing = true
	for p.again = true; p.again; {
		p.again = false
		p.showOnce()
	}
	p.showing = false
}

func (p *Page) showOnce() {
	order := make([]string, len(p.model.entries))
	live := make(map[string]bool, len(order))
	for i, e := range p.model.entries {
		order[i] = e.info.ID
		live[e.info.ID] = true
	}
	for id, c := range p.byID {
		if !live[id] {
			if holdsFocus(c.root) {
				p.command.GrabFocus()
			}
			p.cards.Remove(c.root)
			delete(p.byID, id)
		}
	}
	var before gtk.Widgetter
	for i, e := range p.model.entries {
		id := e.info.ID
		c := p.byID[id]
		if c == nil {
			c = newCard(p, id)
			p.byID[id] = c
			p.cards.InsertChildAfter(c.root, before)
		} else if i >= len(p.order) || p.order[i] != id {
			p.cards.ReorderChildAfter(c.root, before)
		}
		c.show(e.view())
		if e.open {
			if c.options == nil {
				c.options = newOptionBox(p, id)
				c.details.Prepend(c.options.box)
			}
			c.options.show(e.optionsView())
		}
		before = c.root
	}
	p.order = order

	for i, id := range order {
		p.byID[id].rule.SetVisible(i > 0)
	}
	p.message.SetVisible(len(order) == 0)
	p.cards.SetVisible(len(order) > 0)
	if p.model.loaded {
		p.msg.SetText(copybook.Text(copybook.PluginsEmpty))
		p.msgHint.SetVisible(true)
	}
}

func (p *Page) build() {
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.SetHExpand(true)
	p.root.SetVExpand(true)
	p.root.ConnectMap(p.startPolling)
	p.root.ConnectUnmap(p.stopPolling)

	header := gtk.NewBox(gtk.OrientationHorizontal, style.LabelGap)
	header.AddCSSClass(style.ClassHeader)
	headline := label(copybook.Text(copybook.PluginsHeadline), style.ClassHeadline)
	headline.SetVAlign(gtk.AlignCenter)
	header.Append(headline)

	p.msg = wrapped(copybook.Text(copybook.PluginsLoading), style.ClassRowTitle)
	p.msgHint = wrapped(copybook.Text(copybook.PluginsEmptyHint), style.ClassDescription)
	p.msgHint.SetVisible(false)
	p.message = gtk.NewBox(gtk.OrientationVertical, style.Space2)
	p.message.AddCSSClass(style.ClassCard)
	for _, l := range []*gtk.Label{p.msg, p.msgHint} {
		l.SetMarginStart(style.RowInset)
		l.SetMarginEnd(style.RowInset)
	}
	p.msg.SetMarginTop(style.Space12)
	p.msgHint.SetMarginBottom(style.Space4)
	pad := gtk.NewBox(gtk.OrientationVertical, 0)
	pad.SetMarginBottom(style.Space8)
	p.message.Append(p.msg)
	p.message.Append(p.msgHint)
	p.message.Append(pad)

	p.cards = gtk.NewBox(gtk.OrientationVertical, 0)
	p.cards.AddCSSClass(style.ClassCard)
	p.cards.SetVisible(false)

	content := gtk.NewBox(gtk.OrientationVertical, style.SectionGap)
	content.SetMarginStart(style.Gutter)
	content.SetMarginEnd(style.Gutter)
	content.SetMarginTop(style.Space16)
	content.SetMarginBottom(style.Gutter)
	content.Append(p.message)
	content.Append(p.cards)
	content.Append(p.install())

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetHExpand(true)
	scroll.SetVExpand(true)
	scroll.SetChild(content)
	p.root.Append(header)
	p.root.Append(scroll)
}

// install says how to add one. The page runs nothing: the command is text to copy.
func (p *Page) install() *gtk.Box {
	title := label(copybook.Text(copybook.PluginsInstallTitle), style.ClassStrong)
	title.AddCSSClass(style.ClassMuted)
	title.SetMarginStart(style.RowInset)
	p.command = wrapped(copybook.Text(copybook.PluginsInstallCommand), style.ClassMono)
	p.command.SetSelectable(true)
	p.command.AddCSSClass(style.ClassSelectable)
	p.command.SetMarginStart(style.RowInset - style.SelectablePad)
	p.command.SetMarginEnd(style.RowInset - style.SelectablePad)
	p.command.SetMarginTop(style.Space12 - style.SelectablePad)
	p.command.SetMarginBottom(style.Space12 - style.SelectablePad)
	code := gtk.NewBox(gtk.OrientationVertical, 0)
	code.AddCSSClass(style.ClassCard)
	code.Append(p.command)
	b := gtk.NewBox(gtk.OrientationVertical, style.LabelGap)
	b.Append(title)
	b.Append(note(copybook.PluginsInstallHint))
	b.Append(code)
	b.Append(note(copybook.PluginsInstallTrust))
	return b
}

// card is one plugin: a row with its name, a line about it and its switch, which opens to the rest.
type card struct {
	id    string
	shown cardView

	root                  *gtk.Box
	rule                  *gtk.Separator // over every row but the first
	row                   *gtk.Button
	closed, opened        *icon.Widget
	details               *gtk.Box
	options               *optionBox // nil until the row opens
	name, about           *gtk.Label
	description           *gtk.Label
	toggle                *gtk.Switch
	setting               bool // the switch is being set to what is true, not by the user
	remove                *gtk.Button
	problem               *gtk.Box
	problemText           *gtk.Label
	facts                 *gtk.Grid
	mayName, may          *gtk.Label
	sayName, say          *gtk.Label
	question              *gtk.Box
	below                 *gtk.Box // everything under the row
	ask, granting, notice *gtk.Label
	cancel, yes           *gtk.Button
}

func newCard(p *Page, id string) *card {
	c := &card{id: id}
	c.name = label("", style.ClassRowTitle)
	c.name.SetEllipsize(pango.EllipsizeEnd)
	c.description = wrapped("", style.ClassDescription)
	c.description.SetEllipsize(pango.EllipsizeEnd)
	c.description.SetLines(1)
	c.about = label("", style.ClassMeta)
	c.about.SetEllipsize(pango.EllipsizeEnd)
	c.about.SetHExpand(true)
	names := gtk.NewBox(gtk.OrientationVertical, style.Space2)
	names.SetHExpand(true)
	names.SetVAlign(gtk.AlignCenter)
	names.Append(c.name)
	names.Append(c.description)
	c.closed = icon.New(icon.Right, style.IconSize, style.ClassMuted)
	c.opened = icon.New(icon.Down, style.IconSize, style.ClassMuted)
	line := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	line.Append(c.closed)
	line.Append(c.opened)
	line.Append(names)
	c.row = gtk.NewButton()
	c.row.AddCSSClass(style.ClassRow)
	c.row.SetHExpand(true)
	c.row.SetChild(line)
	c.row.ConnectClicked(func() { p.toggle(id) })

	c.remove = gtk.NewButtonWithLabel(copybook.Text(copybook.PluginsRemove))
	c.remove.SetVAlign(gtk.AlignCenter)
	c.remove.ConnectClicked(func() { p.remove(id) })
	c.toggle = gtk.NewSwitch()
	c.toggle.SetVAlign(gtk.AlignCenter)
	c.toggle.ConnectStateSet(func(on bool) bool {
		if c.setting {
			return false
		}
		// The switch follows the model, which may have a question first.
		coreglib.IdleAdd(func() {
			p.flip(id, on)
			c.setSwitch(c.shown)
		})
		return true
	})
	c.toggle.SetMarginEnd(style.RowInset)
	head := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	head.Append(c.row)
	head.Append(c.toggle)

	mark := icon.New(icon.Failed, style.IconSize, style.ClassBad)
	mark.SetVAlign(gtk.AlignStart)
	mark.SetMarginTop(style.Space2)
	c.problemText = wrapped("", style.ClassRowTitle)
	c.problemText.SetHExpand(true)
	c.problem = gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	c.problem.Append(mark)
	c.problem.Append(c.problemText)

	c.facts = gtk.NewGrid()
	c.facts.SetColumnSpacing(style.Space16)
	c.facts.SetRowSpacing(style.Space8)
	fact := func(row int, k copybook.Key) (name, value *gtk.Label) {
		name = label(copybook.Text(k), style.ClassDescription)
		name.SetYAlign(0)
		name.SetSizeRequest(style.Space32, -1)
		value = wrapped("", style.ClassRowTitle)
		value.SetHExpand(true)
		c.facts.Attach(name, 0, row, 1, 1)
		c.facts.Attach(value, 1, row, 1, 1)
		return name, value
	}
	c.mayName, c.may = fact(0, copybook.PluginsMay)
	c.sayName, c.say = fact(1, copybook.PluginsSay)

	foot := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	foot.Append(c.about)
	foot.Append(c.remove)
	c.details = gtk.NewBox(gtk.OrientationVertical, style.Space12)
	c.details.Append(c.facts)
	c.details.Append(foot)

	c.ask = wrapped("", style.ClassTitle)
	c.notice = wrapped(copybook.Text(copybook.PluginsChanged), style.ClassWarn)
	c.granting = wrapped("", style.ClassRowTitle)
	c.cancel = gtk.NewButtonWithLabel(copybook.Text(copybook.PluginsCancel))
	c.cancel.ConnectClicked(func() { p.cancel(id) })
	c.yes = gtk.NewButton()
	c.yes.AddCSSClass(style.ClassPrimary)
	c.yes.ConnectClicked(func() { p.confirm(id) })
	answers := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	answers.SetHAlign(gtk.AlignEnd)
	answers.Append(c.cancel)
	answers.Append(c.yes)
	rule := gtk.NewSeparator(gtk.OrientationHorizontal)
	rule.AddCSSClass(style.ClassHairline)
	c.question = gtk.NewBox(gtk.OrientationVertical, style.Space8)
	for _, w := range []gtk.Widgetter{rule, c.notice, c.ask, c.granting, answers} {
		c.question.Append(w)
	}

	inner := gtk.NewBox(gtk.OrientationVertical, style.Space12)
	c.below = inner
	inner.SetMarginStart(style.RowInset + style.IconSize + style.Space12) // under the name
	inner.SetMarginEnd(style.RowInset)
	inner.SetMarginTop(style.Space4)
	inner.SetMarginBottom(style.Space16)
	for _, w := range []gtk.Widgetter{c.problem, c.details, c.question} {
		inner.Append(w)
	}
	c.rule = gtk.NewSeparator(gtk.OrientationHorizontal)
	c.rule.AddCSSClass(style.ClassHairline)
	c.root = gtk.NewBox(gtk.OrientationVertical, 0)
	c.root.Append(c.rule)
	c.root.Append(head)
	c.root.Append(inner)
	c.paint(cardView{})
	return c
}

func (c *card) show(v cardView) {
	if v != c.shown {
		c.paint(v)
	}
}

func (c *card) paint(v cardView) {
	old := c.shown
	c.shown = v
	setText(c.name, v.name)
	setText(c.about, v.about)
	setOptional(c.description, v.description)
	if v.name != old.name || v.open != old.open {
		accessibleLabel(c.row, copybook.PluginsA11yDetails(v.name, v.open))
		accessibleLabel(c.toggle, copybook.PluginsA11ySwitch(v.name))
		accessibleLabel(c.remove, copybook.PluginsA11yRemove(v.name))
	}
	setText(c.problemText, v.problem)
	c.problem.SetVisible(v.problem != "")
	setOptional(c.may, v.may)
	c.mayName.SetVisible(v.may != "")
	setOptional(c.say, v.say)
	c.sayName.SetVisible(v.say != "")
	c.facts.SetVisible(v.may != "" || v.say != "")

	c.closed.SetVisible(!v.open)
	c.opened.SetVisible(v.open)
	c.details.SetVisible(v.open)
	// An ellipsized label shows one line however many it may have.
	if v.open {
		c.description.SetEllipsize(pango.EllipsizeNone)
	} else {
		c.description.SetEllipsize(pango.EllipsizeEnd)
	}

	asking := v.ask != askNothing
	c.below.SetVisible(v.open || asking || v.problem != "")
	setText(c.ask, v.question)
	setOptional(c.granting, v.granting)
	c.notice.SetVisible(v.changed)
	c.question.SetVisible(asking)
	yes := copybook.PluginsTurnOn
	if v.ask == askRemove {
		yes = copybook.PluginsRemove
	}
	if asking {
		c.yes.SetLabel(copybook.Text(yes))
	}
	c.remove.SetVisible(v.removable)
	// Both stay sensitive while busy, when the model ignores them: GTK takes the focus off an
	// insensitive widget, and the next key would act somewhere else.
	c.setSwitch(v)
}

func (c *card) setSwitch(v cardView) {
	c.setting = true
	c.toggle.SetActive(v.on)
	c.toggle.SetState(v.on)
	c.setting = false
}

// leaveQuestion hands the focus back to the control that asked, before the buttons go.
func (c *card) leaveQuestion(q question) {
	if !c.cancel.HasFocus() && !c.yes.HasFocus() {
		return
	}
	if q == askRemove {
		c.remove.GrabFocus()
		return
	}
	c.toggle.GrabFocus()
}

// label is literal text: a plugin's words never style themselves.
func label(text, class string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetUseMarkup(false)
	l.SetXAlign(0)
	l.AddCSSClass(class)
	return l
}

func wrapped(text, class string) *gtk.Label {
	l := label(text, class)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	return l
}

func note(k copybook.Key) *gtk.Label {
	l := wrapped(copybook.Text(k), style.ClassDescription)
	l.SetMarginStart(style.RowInset)
	l.SetMarginEnd(style.RowInset)
	return l
}

func setText(l *gtk.Label, s string) {
	if l.Text() != s {
		l.SetText(s)
	}
}

func setOptional(l *gtk.Label, s string) {
	setText(l, s)
	l.SetVisible(s != "")
}

func accessibleLabel(w interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, text string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
}
