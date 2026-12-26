//go:build linux

package settings

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// hintChars bounds the natural width of wrapped descriptions so a row never asks for more
// than the page's width; their minimum is one word.
const hintChars = 44

// selectOnPress names the segment gesture that selects on press. GtkButton's own click
// gesture also runs in the capture phase, so the name is what tells them apart.
const selectOnPress = "fazai-select-on-press"

// stripsMaxH caps the feedback strips: a long verbatim error or notice scrolls inside them
// instead of pushing the controls out of the window.
const stripsMaxH = 2 * style.RowHDescribed

// Page is the Settings page: a header with the one primary action (Save), a save-feedback
// line, a neutral notice strip and the grouped controls in their own scroller, ending with
// the link to Setup. Nothing is written until Save (or Enter in a field); a refused save
// keeps every draft and its error, also across Close-free reopens. All methods run on the
// GTK thread.
type Page struct {
	st        state
	post      func(func()) bool
	openSetup func()
	syncing   bool // widgets are being set from the form: their signals are not edits

	root      *gtk.Box
	content   *gtk.Box
	scroll    *gtk.ScrolledWindow
	status    *gtk.Label // "Applied", in the header
	save      *gtk.Button
	discard   *gtk.Button
	strips    *gtk.ScrolledWindow // the failure line and the notice, height-capped
	failure   *gtk.Label          // the last refused save
	notice    *gtk.Box
	noticeMsg *gtk.Label
	dismiss   *gtk.Button

	language, followUp                    *gtk.Entry
	agent, effort, approvals, edge, theme *choice
	takeover, overlay, html               *gtk.Switch
	htmlMissing                           *gtk.Label
	htmlStatus                            func() string // nil leaves the switch out
	speak                                 *speakGroup   // nil without a voice host
	startup                               *startupGroup // nil without ShowStartup
	setupCard                             *gtk.Box
	picker                                *modelPicker
	approvalWarning                       *gtk.Label
	approvalWarningShown                  bool // cached by refresh: the draft is Yolo
	effortShown                           bool // cached by refresh: the effort row is visible
	effortRow                             *gtk.Box
	effortSep                             *gtk.Box
	setup                                 *gtk.Button
	setupHint                             *gtk.Label
}

// New builds the page on the GTK thread without reading or writing anything; Open hydrates
// it. applied runs once per successful save with exactly the saved settings (the HUD edge and
// overlay follow it); openSetup navigates to the Setup page. post is the window's main-loop
// dispatch; only the look for WebKitGTK and the voices need it, because every Controller call
// answers from memory.
//
// htmlStatus says why plugins' own pages can't be shown here, "" when they can; it may look at
// the disk. Without it the page has no switch for them. voices is what reads aloud; nil leaves the
// Voice group out.
func New(ctl core.Controller, post func(func()) bool, applied func(core.Settings), openSetup func(), htmlStatus func() string, voices voice.Host) *Page {
	p := &Page{st: state{ctl: ctl, applied: applied}, post: post, openSetup: openSetup, htmlStatus: htmlStatus}
	if voices != nil {
		p.speak = newSpeakGroup(p, voices)
	}
	p.build()
	p.render()
	return p
}

// Root is the page's widget for the window to place.
func (p *Page) Root() gtk.Widgetter { return p.root }

// Open refreshes the page when it is presented: the first call hydrates from the controller,
// later ones rebase drafts on the current settings. It never writes, and errors and notices
// stay.
func (p *Page) Open() {
	if !p.st.open() {
		return
	}
	p.content.SetSensitive(true)
	p.lookForHTML()
	if p.startup != nil {
		p.startup.Look()
	}
	p.load()
	p.requestModelsForDraft()
	p.refresh()
	p.render()
}

// Apply shows the events the page cares about: every EvNotice in the notice strip, health
// for the setup line, model-list answers and external settings rebases. Anything else is
// ignored without work. Only the events that change the picker's view refresh it; a notice
// updates only the strips and never repaints the form or picker.
func (p *Page) Apply(ev core.Event) {
	if !p.st.apply(ev) {
		return
	}
	if ev.Kind == core.EvNotice {
		p.renderStrips()
		return
	}
	switch ev.Kind {
	case core.EvSettings:
		p.load()
		p.requestModelsForDraft()
		p.refresh()
	case core.EvModels, core.EvHealth:
		p.refresh()
	}
	p.render()
}

// Close releases the callbacks for good; the widgets stop responding.
func (p *Page) Close() {
	p.st.close()
	p.openSetup = nil
	if p.speak != nil {
		p.speak.panel.Close()
	}
	if p.startup != nil {
		p.startup.Close()
	}
	p.root.SetSensitive(false)
}

// ---- building ----

func (p *Page) build() {
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.SetHExpand(true)
	p.root.SetVExpand(true)
	p.root.Append(p.buildHeader())
	p.root.Append(p.buildStrips())

	p.content = gtk.NewBox(gtk.OrientationVertical, style.SectionGap)
	p.content.SetMarginStart(style.Gutter)
	p.content.SetMarginEnd(style.Gutter)
	p.content.SetMarginTop(style.Space16) // clear of the header's hairline
	p.content.SetMarginBottom(style.Gutter)
	p.content.SetSensitive(false) // until Open hydrates the form
	p.content.Append(p.buildAgent())
	p.content.Append(p.buildApprovals())
	p.content.Append(p.buildDictation())
	p.content.Append(p.buildShortcuts())
	if p.speak != nil {
		p.content.Append(p.speak.box)
	}
	p.content.Append(p.buildScreen())
	p.setupCard = p.buildSetup()
	p.content.Append(p.setupCard)

	p.scroll = gtk.NewScrolledWindow()
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetVExpand(true)
	p.scroll.SetChild(p.content)
	p.root.Append(p.scroll)
}

func (p *Page) buildHeader() *gtk.Box {
	h := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	h.AddCSSClass(style.ClassHeader)
	title := newLabel(copybook.Text(copybook.SettingsTitle), style.ClassHeadline)
	title.SetHExpand(true)
	title.SetVAlign(gtk.AlignCenter)
	h.Append(title)

	p.status = newLabel(copybook.Text(copybook.SettingsApplied), style.ClassMeta)
	p.status.SetVAlign(gtk.AlignCenter)
	h.Append(p.status)

	p.discard = gtk.NewButtonWithLabel(copybook.Text(copybook.SettingsDiscard))
	p.discard.SetVAlign(gtk.AlignCenter)
	p.discard.ConnectClicked(p.onDiscard)
	h.Append(p.discard)

	p.save = gtk.NewButtonWithLabel(copybook.Text(copybook.SettingsSave))
	p.save.AddCSSClass(style.ClassPrimary)
	p.save.SetVAlign(gtk.AlignCenter)
	p.save.ConnectClicked(p.onSave)
	h.Append(p.save)
	return h
}

// buildStrips makes the save failure line and the notice strip. They sit outside the
// controls' scroller so feedback stays in view wherever the controls are scrolled, in their
// own scroller that grows with them up to stripsMaxH.
func (p *Page) buildStrips() *gtk.ScrolledWindow {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	b.SetMarginStart(style.Gutter)
	b.SetMarginEnd(style.Gutter)

	p.failure = newWrapped("", style.ClassStrong)
	p.failure.SetMarginTop(style.Space12)
	b.Append(p.failure)

	p.notice = gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	p.notice.AddCSSClass(style.ClassCard)
	p.notice.SetMarginTop(style.Space12)
	b.SetMarginBottom(style.Space12)
	p.noticeMsg = newWrapped("", style.ClassBody)
	p.noticeMsg.SetHExpand(true)
	p.noticeMsg.SetMarginStart(style.RowInset)
	p.noticeMsg.SetMarginTop(style.Space8)
	p.noticeMsg.SetMarginBottom(style.Space8)
	p.notice.Append(p.noticeMsg)
	p.dismiss = gtk.NewButtonWithLabel(copybook.Text(copybook.SettingsDismiss))
	p.dismiss.SetVAlign(gtk.AlignStart) // stays at the top of a long notice
	p.dismiss.SetMarginTop(style.Space8)
	p.dismiss.SetMarginEnd(style.Space8)
	p.dismiss.ConnectClicked(p.onDismiss)
	p.notice.Append(p.dismiss)
	b.Append(p.notice)

	p.strips = gtk.NewScrolledWindow()
	p.strips.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.strips.SetPropagateNaturalHeight(true)
	p.strips.SetMaxContentHeight(stripsMaxH)
	p.strips.SetChild(b)
	return p.strips
}

// buildAgent groups the agent choice, its inline model picker and the effort choice. The
// picker is one card row: setup status stays separate from catalog status, and the bounded
// list scrolls inside it. Effort is the last row so OpenCode can hide the row and its own
// hairline without disturbing the picker.
func (p *Page) buildAgent() *gtk.Box {
	p.agent = p.newChoice(copybook.SettingsAgent, copybook.SettingsAgentHint, AgentOptions(), func(f *Form, v string) {
		if p.st.setAgent(core.AgentKind(v)) {
			p.syncAgentSearch()
			p.requestModelsForDraft()
		}
	})
	p.picker = newModelPicker(p)
	p.effort = p.newChoice(copybook.SettingsEffort, copybook.SettingsEffortHint, EffortOptions(),
		func(f *Form, v string) { f.Effort = core.Effort(v) })

	g := gtk.NewBox(gtk.OrientationVertical, style.LabelGap)
	g.Append(heading(copybook.SettingsGroupAgent))
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass(style.ClassCard)
	card.Append(stackedRow(icon.Agent, copybook.SettingsAgent, copybook.SettingsAgentHint, p.agent.box))
	card.Append(hairline())
	card.Append(p.picker.box)
	p.effortSep = hairline()
	card.Append(p.effortSep)
	p.effortRow = stackedRow(icon.Effort, copybook.SettingsEffort, copybook.SettingsEffortHint, p.effort.box)
	card.Append(p.effortRow)
	g.Append(card)
	return g
}

func (p *Page) buildApprovals() *gtk.Box {
	p.approvalWarning = newWrapped(copybook.Text(copybook.SettingsYoloWarning), style.ClassStrong)
	p.approvals = p.newChoice(copybook.SettingsApprovals, copybook.SettingsApprovalsHint, ApprovalOptions(),
		func(f *Form, v string) { f.Approvals = core.ApprovalMode(v) })
	p.takeover = p.newSwitch(copybook.SettingsTakeover, copybook.SettingsTakeoverHint,
		func(f *Form, on bool) { f.NeedTakeover = on })
	approvalControl := gtk.NewBox(gtk.OrientationVertical, style.Space8)
	approvalControl.Append(p.approvals.box)
	approvalControl.Append(p.approvalWarning)
	return group(copybook.SettingsGroupApprovals,
		stackedRow(icon.Shield, copybook.SettingsApprovals, copybook.SettingsApprovalsHint, approvalControl),
		inlineRow(icon.Mouse, copybook.SettingsTakeover, copybook.SettingsTakeoverHint, p.takeover))
}

func (p *Page) buildDictation() *gtk.Box {
	p.language = p.newEntry(copybook.SettingsLanguage, copybook.SettingsLanguageHint,
		copybook.SettingsLanguagePlaceholder, 12, func(f *Form, v string) { f.Language = v })
	p.followUp = p.newEntry(copybook.SettingsFollowUp, copybook.SettingsFollowUpHint, "", 12,
		func(f *Form, v string) { f.ContinueWithin = v })
	return group(copybook.SettingsGroupDictation,
		inlineRow(icon.Mic, copybook.SettingsLanguage, copybook.SettingsLanguageHint, p.language),
		inlineRow(icon.Clock, copybook.SettingsFollowUp, copybook.SettingsFollowUpHint, p.followUp))
}

func (p *Page) buildScreen() *gtk.Box {
	p.overlay = p.newSwitch(copybook.SettingsOverlay, copybook.SettingsOverlayHint,
		func(f *Form, on bool) { f.ShowOverlay = on })
	p.edge = p.newChoice(copybook.SettingsHUDEdge, copybook.SettingsHUDEdgeHint, EdgeOptions(),
		func(f *Form, v string) { f.HUDEdge = core.HUDEdge(v) })
	p.theme = p.newChoice(copybook.SettingsTheme, copybook.SettingsThemeHint, ThemeOptions(),
		func(f *Form, v string) { f.Theme = core.Theme(v) })
	rows := []gtk.Widgetter{
		inlineRow(icon.Pointer, copybook.SettingsOverlay, copybook.SettingsOverlayHint, p.overlay),
		inlineRow(icon.Edge, copybook.SettingsHUDEdge, copybook.SettingsHUDEdgeHint, p.edge.box),
		inlineRow(icon.Moon, copybook.SettingsTheme, copybook.SettingsThemeHint, p.theme.box),
	}
	if p.htmlStatus != nil {
		rows = append(rows, p.buildHTML())
	}
	return group(copybook.SettingsGroupScreen, rows...)
}

func (p *Page) buildHTML() *gtk.Box {
	p.html = p.newSwitch(copybook.SettingsHTML, copybook.SettingsHTMLHint,
		func(f *Form, on bool) { f.AllowHTML = on })
	p.htmlMissing = newWrapped("", style.ClassDescription)
	p.htmlMissing.AddCSSClass(style.ClassWarn)
	p.htmlMissing.SetVisible(false)
	text := rowText(copybook.SettingsHTML, copybook.SettingsHTMLHint)
	text.Append(p.htmlMissing)
	left := withIcon(icon.Picture, text)
	left.SetHExpand(true)
	left.SetVAlign(gtk.AlignCenter)
	r := gtk.NewBox(gtk.OrientationHorizontal, style.Space16)
	r.AddCSSClass(style.ClassRow)
	r.Append(left)
	r.Append(p.html)
	return r
}

// lookForHTML asks off the GTK thread what is installed, each time the page is opened.
func (p *Page) lookForHTML() {
	if p.htmlStatus == nil {
		return
	}
	go func() {
		why := p.htmlStatus()
		p.post(func() {
			if p.st.closed {
				return
			}
			if why != "" {
				p.htmlMissing.SetText(copybook.SettingsHTMLMissing(why))
			}
			p.htmlMissing.SetVisible(why != "")
		})
	}()
}

// buildSetup is the link to the Setup page, where Hex, start at login and the key bindings
// are checked. Its description carries the Hex status when Hex has a problem.
func (p *Page) buildSetup() *gtk.Box {
	p.setup = gtk.NewButton()
	p.setup.AddCSSClass(style.ClassRow)
	text := gtk.NewBox(gtk.OrientationVertical, style.Space2)
	text.Append(newWrapped(copybook.Text(copybook.SettingsSetupLink), style.ClassRowTitle))
	p.setupHint = newWrapped("", style.ClassDescription)
	text.Append(p.setupHint)
	p.setup.SetChild(withIcon(icon.Checklist, text))
	p.setup.ConnectClicked(p.onSetup)
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass(style.ClassCard)
	card.Append(p.setup)
	return card
}

// ---- controls ----

func (p *Page) newEntry(title, hint, placeholder copybook.Key, chars int, set func(*Form, string)) *gtk.Entry {
	e := gtk.NewEntry()
	e.SetWidthChars(chars)
	e.SetVAlign(gtk.AlignCenter)
	if placeholder != "" {
		e.SetPlaceholderText(copybook.Text(placeholder))
	}
	describe(e, copybook.Text(title), copybook.Text(hint))
	e.ConnectChanged(func() {
		if p.syncing || p.st.closed || p.st.form == nil {
			return
		}
		set(p.st.form, e.Text())
		p.st.edited()
		p.refresh()
		p.render()
	})
	e.ConnectActivate(p.onSave) // Enter in a field saves, like the Save button
	return e
}

func (p *Page) newSwitch(title, hint copybook.Key, set func(*Form, bool)) *gtk.Switch {
	s := gtk.NewSwitch()
	s.SetVAlign(gtk.AlignCenter)
	describe(s, copybook.Text(title), copybook.Text(hint))
	s.NotifyProperty("active", func() {
		if p.syncing || p.st.closed || p.st.form == nil {
			return
		}
		set(p.st.form, s.Active())
		p.st.edited()
		p.refresh()
		p.render()
	})
	return s
}

// choice is an inline segmented choice for a short enum: grouped toggle buttons in one track,
// at most one pressed. The pressed segment is a raised chip with an outline of its own, so
// choosing never shifts the row; assistive technology reads the pressed state. Selection
// lands on press.
type choice struct {
	box     *gtk.Box
	buttons []*gtk.ToggleButton
	values  []string
}

func (p *Page) newChoice(title, hint copybook.Key, opts []Option, set func(*Form, string)) *choice {
	c := &choice{box: gtk.NewBox(gtk.OrientationHorizontal, style.Space2)}
	c.box.AddCSSClass(style.ClassSegments)
	c.box.SetHAlign(gtk.AlignStart)
	c.box.SetVAlign(gtk.AlignCenter)
	about := copybook.SettingsAbout(title, hint)
	for i, o := range opts {
		b := gtk.NewToggleButton()
		b.AddCSSClass(style.ClassSegment) // the compact segment padding
		if i > 0 {
			b.SetGroup(c.buttons[0])
		}
		// Ellipsized, so a narrow window shrinks the segments instead of widening the
		// page; the accessible name stays whole.
		text := newLabel(copybook.Text(o.Label))
		text.SetEllipsize(pango.EllipsizeEnd)
		b.SetChild(text)
		optionAbout := about
		if o.Detail != "" {
			optionAbout += " " + copybook.Text(o.Detail)
		}
		describe(b, copybook.Text(o.Label), optionAbout)

		press := gtk.NewGestureClick()
		press.SetName(selectOnPress)
		press.SetPropagationPhase(gtk.PhaseCapture)
		press.ConnectPressed(func(int, float64, float64) {
			if b.IsSensitive() && !b.Active() {
				b.SetActive(true)
			}
		})
		b.AddController(press)

		value := o.Value
		b.ConnectToggled(func() {
			c.render()
			if !b.Active() || p.syncing || p.st.closed || p.st.form == nil {
				return
			}
			set(p.st.form, value)
			p.st.edited()
			p.refresh()
			p.render()
		})
		c.box.Append(b)
		c.buttons = append(c.buttons, b)
		c.values = append(c.values, value)
	}
	c.render()
	return c
}

// set presses the segment holding v, or none when v is not one of them.
func (c *choice) set(v string) {
	for i, b := range c.buttons {
		if c.values[i] == v {
			b.SetActive(true)
			return
		}
	}
	for _, b := range c.buttons {
		b.SetActive(false)
	}
}

// render shows the pressed state.
func (c *choice) render() {
	for _, b := range c.buttons {
		if b.Active() {
			b.AddCSSClass(style.ClassSelected)
		} else {
			b.RemoveCSSClass(style.ClassSelected)
		}
	}
}

// ---- actions ----

func (p *Page) onSave() {
	p.st.save()
	// A save rebases untouched fields onto the controller's current settings before an
	// EvSettings echo arrives; load mirrors the form (including kept drafts on failure) back
	// into every widget without counting as an edit, so the echo has nothing left to fix.
	p.load()
	p.requestModelsForDraft()
	p.refresh()
	p.render()
}

func (p *Page) onDiscard() {
	p.st.discard()
	p.load()
	p.requestModelsForDraft()
	p.refresh()
	p.render()
}

func (p *Page) onDismiss() {
	p.st.dismiss()
	p.refresh()
	p.renderStrips()
}

func (p *Page) onSetup() {
	if p.st.closed || p.openSetup == nil {
		return
	}
	p.openSetup()
}

// ---- form to widgets ----

// load sets every control from the form without counting as an edit. Entry text is only
// replaced when it differs, so a reopen keeps the cursor of an unchanged draft.
func (p *Page) load() {
	if p.st.closed {
		return
	}
	f := p.st.form
	if f == nil {
		return
	}
	p.syncing = true
	defer func() { p.syncing = false }()
	setText(p.language, f.Language)
	setText(p.followUp, f.ContinueWithin)
	if agent := p.st.agent(); agent != "" {
		p.agent.set(string(agent))
		setText(p.picker.search, p.st.catalogView(agent).Query)
	}
	p.effort.set(string(f.Effort))
	p.approvals.set(string(f.Approvals))
	p.edge.set(string(f.HUDEdge))
	p.theme.set(string(f.Theme))
	p.takeover.SetActive(f.NeedTakeover)
	p.overlay.SetActive(f.ShowOverlay)
	if p.html != nil {
		p.html.SetActive(f.AllowHTML)
	}
	if p.speak != nil {
		p.speak.load(f)
	}
}

func setText(e *gtk.Entry, v string) {
	if e.Text() != v {
		e.SetText(v)
	}
}

// render applies widget values from cached state only. It never changes the form, the
// picker's cached view/page or focus: event and action handlers call refresh first.
func (p *Page) render() {
	dirty := p.st.dirty()
	p.save.SetSensitive(dirty)
	p.discard.SetSensitive(dirty)
	p.status.SetVisible(p.st.saved)

	p.renderStrips()
	setShown(p.approvalWarning, p.approvalWarningShown)

	hint := copybook.Text(copybook.SettingsSetupLinkHint)
	if p.st.hex != "" {
		hint = p.st.hex
	}
	if p.setupHint.Text() != hint {
		p.setupHint.SetText(hint)
		describe(p.setup, copybook.Text(copybook.SettingsSetupLink), hint)
	}
	p.renderAgent()
	if p.speak != nil {
		p.speak.render()
	}
}

// renderStrips applies the failure line, the notice text and the one rule for strip
// visibility. Full renders, notice-only events and dismissal all share it.
func (p *Page) renderStrips() {
	setLabelText(p.failure, copybook.SettingsSaveFailed(p.st.failed))
	setShown(p.failure, p.st.failed != "")
	setLabelText(p.noticeMsg, p.st.notice)
	setShown(p.notice, p.st.notice != "")
	setShown(p.strips, p.st.failed != "" || p.st.notice != "")
}

// refresh is the event-time state step: it moves the draft view into the picker cache and
// caches effort visibility, then hands focus off controls an action just disabled, hid or
// cleared. render paints the cached values.
func (p *Page) refresh() {
	if p.st.closed || p.picker == nil {
		return
	}
	if agent := p.st.agent(); agent == "" {
		p.picker.refresh(CatalogView{})
	} else {
		p.picker.refresh(p.st.catalogView(agent))
	}
	p.approvalWarningShown = p.st.form != nil && p.st.form.Approvals == core.ApproveYolo
	p.effortShown = p.st.effortVisible()
	if p.speak != nil {
		p.speak.refresh()
	}
	if !p.effortShown {
		for _, b := range p.effort.buttons {
			if b.IsFocus() && len(p.agent.buttons) > 0 {
				p.agent.buttons[0].GrabFocus()
				break
			}
		}
	}
	dirty := p.st.dirty()
	if (!dirty && (p.save.IsFocus() || p.discard.IsFocus())) || (p.st.notice == "" && p.dismiss.IsFocus()) {
		p.content.ChildFocus(gtk.DirTabForward)
	}
}

// requestModelsForDraft asks for the draft agent's catalog when nothing is in flight and
// nothing is cached. Only actions that can open or switch the draft agent call it; rendering
// never does I/O.
func (p *Page) requestModelsForDraft() { p.st.requestModelsForDraft() }

// syncAgentSearch updates the search field after a real agent switch cleared the stored
// query, without counting as a user edit.
func (p *Page) syncAgentSearch() {
	if p.picker == nil {
		return
	}
	agent := p.st.agent()
	if agent == "" {
		return
	}
	was := p.syncing
	p.syncing = true
	defer func() { p.syncing = was }()
	setText(p.picker.search, p.st.catalogView(agent).Query)
}

// renderAgent paints the picker from its cached view and the cached effort visibility. It
// reads no form state and changes neither view/page nor focus.
func (p *Page) renderAgent() {
	if p.picker == nil {
		return
	}
	p.picker.apply()
	setShown(p.effortRow, p.effortShown)
	setShown(p.effortSep, p.effortShown)
}

// ---- small widgets ----

func newLabel(text string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetXAlign(0)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

func newWrapped(text string, classes ...string) *gtk.Label {
	l := newLabel(text, classes...)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar) // an unbroken path or token still wraps
	l.SetMaxWidthChars(hintChars)
	return l
}

// describe sets a control's accessible name and description.
func describe(a interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, label, description string) {
	a.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(label), *coreglib.NewValue(description)})
}

// group is a section title over a card of rows split by hairlines.
func group(title copybook.Key, rows ...gtk.Widgetter) *gtk.Box {
	g := gtk.NewBox(gtk.OrientationVertical, style.LabelGap)
	g.Append(heading(title))
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass(style.ClassCard)
	for i, r := range rows {
		if i > 0 {
			card.Append(hairline())
		}
		card.Append(r)
	}
	g.Append(card)
	return g
}

// heading names a group, quieter than the rows under it.
func heading(title copybook.Key) *gtk.Label {
	l := newLabel(copybook.Text(title), style.ClassStrong, style.ClassMuted)
	l.SetMarginStart(style.RowInset)
	return l
}

func hairline() *gtk.Box {
	line := gtk.NewBox(gtk.OrientationHorizontal, 0)
	line.AddCSSClass(style.ClassHairline)
	return line
}

func rowText(title, hint copybook.Key) *gtk.Box {
	t := gtk.NewBox(gtk.OrientationVertical, style.Space2)
	t.SetVAlign(gtk.AlignCenter)
	t.Append(newWrapped(copybook.Text(title), style.ClassRowTitle))
	t.Append(newWrapped(copybook.Text(hint), style.ClassDescription))
	return t
}

// withIcon puts a row's icon in front of content, level with its first line.
func withIcon(i icon.Icon, content gtk.Widgetter) *gtk.Box {
	mark := icon.New(i, style.IconSize, style.ClassIcon)
	mark.SetVAlign(gtk.AlignStart)
	mark.SetMarginTop(style.RowMarkTop)
	b := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	b.Append(mark)
	gtk.BaseWidget(content).SetHExpand(true)
	b.Append(content)
	return b
}

// inlineRow puts the control at the end of the row, beside its title and description.
func inlineRow(i icon.Icon, title, hint copybook.Key, control gtk.Widgetter) *gtk.Box {
	r := gtk.NewBox(gtk.OrientationHorizontal, style.Space16)
	r.AddCSSClass(style.ClassRow)
	text := withIcon(i, rowText(title, hint))
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	r.Append(text)
	r.Append(control)
	return r
}

// stackedRow puts a wide control under its title and description.
func stackedRow(i icon.Icon, title, hint copybook.Key, control gtk.Widgetter) *gtk.Box {
	inner := gtk.NewBox(gtk.OrientationVertical, style.Space8)
	inner.Append(rowText(title, hint))
	inner.Append(control)
	r := gtk.NewBox(gtk.OrientationVertical, 0)
	r.AddCSSClass(style.ClassRow)
	r.Append(withIcon(i, inner))
	return r
}
