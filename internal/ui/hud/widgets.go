//go:build linux

package hud

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Row metrics inside the open capsule, from the style tokens.
const (
	rowGap     = style.LabelGap
	replyLines = layout.ReplyLines
	replyOpen  = layout.ReplyOpen
	detailMax  = 3 * style.CapsuleRowH
)

// detailMin is what is left of the box on an output too small for the panel around it.
var detailMin = 3 * style.TypeMono.Line

// replyClosed is the collapsed reply: three body lines.
var replyClosed = replyLines * style.TypeBody.Line

// widgets is the capsule's tree. It is built once, prewarmed, and only ever updated in
// place: showing a scene toggles visibility and sets the text that changed.
type widgets struct {
	win     *gtk.Window
	stage   *gtk.Box
	capsule *gtk.Box
	clip    *gtk.ScrolledWindow
	content *gtk.Box
	// overflow is whether the clip shows its scrollbar; see setOverflow.
	overflow bool

	header    *gtk.Box
	field     *gtk.DrawingArea
	label     *gtk.Label
	words     *gtk.Box
	stable    *gtk.Label
	tentative *gtk.Label
	yoloIcon  *icon.Widget
	yolo      *gtk.Label
	count     *gtk.Label
	halt      *gtk.Button // stops a busy turn, where close dismisses a resting one
	close     *gtk.Button
	lead      layout.Lead
	leadBox   *gtk.Box

	rows     *gtk.Box
	notice   *gtk.Label
	takeover *gtk.Label
	errText  *gtk.Label

	paused *gtk.Box
	reason *gtk.Label
	stop   *gtk.Button
	resume *gtk.Button

	approval      *gtk.Box
	approvalTitle *gtk.Label
	risk          *gtk.Label
	how, note     *gtk.Label
	detailScroll  *gtk.ScrolledWindow
	detail        *gtk.Label
	wrapMarks     *gtk.DrawingArea // beside detail, see drawContinued
	detailLong    bool             // detail is taller than its box
	answer        *gtk.Box
	answerID      string
	deny          *gtk.Button // nil until a question arrives
	allow         *gtk.Button
	unread        bool // allow waits for the rest of the question to be seen
	onAnswer      func(id string, allow bool)

	replyBox    *gtk.Box
	replyScroll *gtk.ScrolledWindow
	reply       *gtk.Label
	expand      *gtk.Button
	// replyScrolls is whether the reply card may show its scrollbar; see setReplyScrolls.
	replyScrolls bool

	entry *gtk.Entry
	hints *gtk.Box // what Enter and Esc do in the entry
}

func newLabel(classes ...string) *gtk.Label {
	l := gtk.NewLabel("")
	l.SetXAlign(0)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

// textLabel is a wrapping, selectable label for literal multi-line text.
func textLabel(classes ...string) *gtk.Label {
	l := newLabel(classes...)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetSelectable(true)
	l.SetFocusable(false)
	return l
}

// proseLabel wraps and is never cut: what it says is part of what the user agrees to.
func proseLabel(classes ...string) *gtk.Label {
	l := newLabel(classes...)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	return l
}

func button(text string, primary bool) *gtk.Button {
	b := gtk.NewButtonWithLabel(text)
	if primary {
		b.AddCSSClass("fazai-primary")
	}
	return b
}

// answerRow shares its width equally between its buttons, primary last.
func answerRow(buttons ...*gtk.Button) *gtk.Box {
	row := gtk.NewBox(gtk.OrientationHorizontal, rowGap)
	row.SetHomogeneous(true)
	row.SetMarginTop(style.Space4)
	for _, b := range buttons {
		appendAnswer(row, b)
	}
	return row
}

func appendAnswer(row *gtk.Box, b *gtk.Button) {
	b.AddCSSClass("fazai-answer")
	b.SetHExpand(true)
	row.Append(b)
}

// cornerButton is the header's icon-only button, one square target.
func cornerButton(name copybook.Key) *gtk.Button {
	b := gtk.NewButton()
	b.SetChild(icon.New(icon.Cross, style.IconSize))
	b.AddCSSClass("fazai-close")
	b.SetSizeRequest(style.CloseTarget, style.CloseTarget)
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(copybook.Text(name))
	accessibleLabel(&b.Widget.Accessible, copybook.Text(name))
	return b
}

// keyHint is a key and what it does.
func keyHint(key, does copybook.Key) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	k := newLabel("fazai-key")
	k.SetText(copybook.Text(key))
	d := newLabel("fazai-meta")
	d.SetText(copybook.Text(does))
	b.Append(k)
	b.Append(d)
	return b
}

func accessibleLabel(a interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, text string) {
	a.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
}

func buildWidgets() *widgets {
	w := &widgets{}
	w.win = gtk.NewWindow()
	w.win.SetDecorated(false)
	w.win.SetResizable(false)
	w.win.AddCSSClass(windowClass)

	w.stage = gtk.NewBox(gtk.OrientationHorizontal, 0)
	w.capsule = gtk.NewBox(gtk.OrientationVertical, 0)
	w.capsule.AddCSSClass("fazai-hud")
	w.capsule.SetOverflow(gtk.OverflowHidden)
	w.capsule.SetHAlign(gtk.AlignCenter)
	w.capsule.SetHExpand(true)
	accessibleLabel(&w.capsule.Widget.Accessible, copybook.Text(copybook.HUDA11yCapsule))

	// The clip lets the capsule be smaller than its content while it morphs: neither
	// policy gives it a content minimum, and without natural-size propagation the
	// capsule's size request alone decides its size. Vertically it scrolls, for a panel
	// taller than the output allows; its scrollbar shows only then (setOverflow).
	w.clip = gtk.NewScrolledWindow()
	w.clip.SetPolicy(gtk.PolicyExternal, gtk.PolicyExternal)
	w.clip.SetHExpand(true)
	w.clip.SetVExpand(true)
	w.content = gtk.NewBox(gtk.OrientationVertical, 0)
	w.content.SetVAlign(gtk.AlignStart)
	w.clip.SetChild(w.content)
	w.capsule.Append(w.clip)
	w.stage.Append(w.capsule)
	w.win.SetChild(w.stage)

	w.buildHeader()
	w.buildRows()
	w.hideAll()
	return w
}

func (w *widgets) buildHeader() {
	w.header = gtk.NewBox(gtk.OrientationHorizontal, rowGap)
	w.header.SetMarginStart(style.RowInset)
	w.header.SetMarginEnd(style.Space8)

	w.field = gtk.NewDrawingArea()
	w.field.SetContentWidth(int(dots.Width))
	w.field.SetContentHeight(int(dots.Height))
	w.field.SetVAlign(gtk.AlignCenter)
	w.field.SetCanTarget(false)

	w.label = newLabel("fazai-label", "fazai-state-label")
	w.label.SetEllipsize(pango.EllipsizeEnd)
	w.label.SetSingleLineMode(true)
	w.label.SetHExpand(true)

	// Live words: settled words keep their newest end visible; tentative words follow,
	// dimmer, and give way first.
	w.words = gtk.NewBox(gtk.OrientationHorizontal, style.Space4)
	w.words.SetHExpand(true)
	w.stable = newLabel("fazai-label")
	w.stable.SetEllipsize(pango.EllipsizeStart)
	w.stable.SetSingleLineMode(true)
	w.tentative = newLabel("fazai-label", "fazai-tentative")
	w.tentative.SetEllipsize(pango.EllipsizeEnd)
	w.tentative.SetSingleLineMode(true)
	w.tentative.SetHExpand(true)
	w.words.Append(w.stable)
	w.words.Append(w.tentative)

	w.yoloIcon = icon.New(icon.Bolt, yoloIconSize, "fazai-yolo-icon")
	w.yolo = newLabel("fazai-meta")
	w.yolo.SetText(copybook.Text(copybook.HUDYolo))
	w.yolo.SetSingleLineMode(true)

	w.count = newLabel("fazai-meta", "fazai-tabular")

	w.close = cornerButton(copybook.HUDClose)
	// Stopping is for the pointer: the keyboard already has Esc, and Tab from a new question
	// must reach Deny first.
	w.halt = cornerButton(copybook.HUDStop)
	w.halt.SetCanFocus(false)

	// The lead (mark, then label or words) takes the spare width, so the counter and the
	// close button end the header on the right whether or not any text is shown.
	lead := gtk.NewBox(gtk.OrientationHorizontal, rowGap)
	lead.SetHExpand(true)
	for _, c := range []gtk.Widgetter{w.field, w.label, w.words} {
		lead.Append(c)
	}
	w.leadBox = lead
	yolo := gtk.NewBox(gtk.OrientationHorizontal, style.Space4)
	yolo.SetHAlign(gtk.AlignEnd)
	yolo.Append(w.yoloIcon)
	yolo.Append(w.yolo)
	for _, c := range []gtk.Widgetter{lead, yolo, w.count, w.halt, w.close} {
		w.header.Append(c)
	}
	w.content.Append(w.header)
}

func (w *widgets) buildRows() {
	w.rows = gtk.NewBox(gtk.OrientationVertical, rowGap)
	w.rows.SetMarginStart(style.RowInset)
	w.rows.SetMarginEnd(style.RowInset)
	w.rows.SetMarginBottom(style.RowInset)

	w.notice = textLabel("fazai-meta")
	w.takeover = newLabel("fazai-meta")
	w.takeover.SetText(copybook.Text(copybook.HUDTakeoverOff))
	w.errText = textLabel("fazai-label")

	w.paused = gtk.NewBox(gtk.OrientationVertical, rowGap)
	w.reason = textLabel("fazai-label")
	w.stop = button(copybook.Text(copybook.HUDStop), false)
	w.resume = button(copybook.Text(copybook.HUDResume), true)
	w.paused.Append(w.reason)
	w.paused.Append(answerRow(w.stop, w.resume))

	w.approval = gtk.NewBox(gtk.OrientationVertical, rowGap)
	w.approvalTitle = proseLabel("fazai-approval-title")
	w.risk = proseLabel("fazai-approval-risk")
	// Outside the box with the command, which could otherwise imitate them.
	w.how = proseLabel("fazai-approval-risk")
	w.note = proseLabel("fazai-approval-risk")
	// The command is shown exactly, except that characters which draw nothing or reorder text
	// show as U+FFFD (layout.VisibleCommand). No ellipsis, selectable, scrolling down inside a
	// bounded box. It wraps, since what runs off the side could be missed; a line that goes on
	// from the one above has a mark beside it, except in fazai's own sentences (Approval.Prose).
	w.detail = newLabel("fazai-approval-detail")
	w.detail.SetSelectable(true)
	w.detail.SetWrap(true)
	w.detail.SetHExpand(true)
	w.detail.SetWrapMode(pango.WrapWordChar)
	w.detail.SetEllipsize(pango.EllipsizeNone)
	w.detail.SetYAlign(0)
	w.wrapMarks = gtk.NewDrawingArea()
	w.wrapMarks.SetContentWidth(style.Space4)
	w.wrapMarks.SetDrawFunc(w.drawContinued)
	body := gtk.NewBox(gtk.OrientationHorizontal, 0)
	body.Append(w.wrapMarks)
	body.Append(w.detail)
	w.detailScroll = gtk.NewScrolledWindow()
	w.detailScroll.AddCSSClass("fazai-approval-box")
	w.detailScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	w.detailScroll.SetPropagateNaturalHeight(true)
	w.detailScroll.SetMaxContentHeight(detailMax)
	w.detailScroll.SetChild(body)
	w.answer = answerRow()
	w.approval.Append(w.approvalTitle)
	w.approval.Append(w.detailScroll)
	w.approval.Append(w.how)
	w.approval.Append(w.note)
	w.approval.Append(w.risk)
	w.approval.Append(w.answer)

	w.replyBox = gtk.NewBox(gtk.OrientationVertical, style.Space4)
	w.reply = textLabel()
	w.reply.SetYAlign(0)
	// The card is as tall as its text up to its cap (setExpanded); it has no minimum, so a
	// one-line reply is one line high. Its scrollbar comes only past the collapsed cap.
	w.replyScroll = gtk.NewScrolledWindow()
	w.replyScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyExternal)
	w.replyScroll.SetPropagateNaturalHeight(true)
	w.replyScroll.SetChild(w.reply)
	w.expand = button(copybook.Text(copybook.HUDExpand), false)
	w.expand.SetHAlign(gtk.AlignEnd)
	w.replyBox.Append(w.replyScroll)
	w.replyBox.Append(w.expand)

	w.entry = gtk.NewEntry()
	w.entry.AddCSSClass("fazai-entry")
	w.entry.SetPlaceholderText(copybook.Text(copybook.HUDEntryPrompt))
	accessibleLabel(&w.entry.Widget.Accessible, copybook.Text(copybook.HUDA11yEntry))

	w.hints = gtk.NewBox(gtk.OrientationHorizontal, style.Space16)
	w.hints.Append(keyHint(copybook.HUDEntrySendKey, copybook.HUDEntrySend))
	w.hints.Append(keyHint(copybook.HUDEntryCloseKey, copybook.HUDEntryClose))

	for _, c := range []gtk.Widgetter{w.notice, w.takeover, w.errText, w.paused, w.approval, w.replyBox, w.entry, w.hints} {
		w.rows.Append(c)
	}
	w.content.Append(w.rows)
}

// overflows reports that the content would make the capsule taller than height, the one
// it was given on its output: the output capped a panel, and the rest scrolls. Island and
// banner are fixed, so they never do.
func overflows(shape layout.Shape, measured, height int) bool {
	return layout.Height(shape, measured, 0) > height
}

// setOverflow shows the clip's vertical scrollbar only while on. An automatic policy makes
// the clip at least as tall as its scrollbar (46 under Adwaita), more than an island or a
// banner and more than a morphing capsule may be; the external policy has no such minimum
// and still scrolls by wheel, touch and focus. It only touches GTK on a change.
func (w *widgets) setOverflow(on bool) {
	if on == w.overflow {
		return
	}
	w.overflow = on
	policy := gtk.PolicyExternal
	if on {
		policy = gtk.PolicyAutomatic
	}
	w.clip.SetPolicy(gtk.PolicyExternal, policy)
}

// setReplyScrolls lets the reply card show its scrollbar only while on: the reply is past
// its collapsed cap. An automatic policy holds the card at least as tall as its scrollbar
// (46 under Adwaita), a blank band below a short reply; past the cap the card is taller
// than that anyway. It only touches GTK on a change.
func (w *widgets) setReplyScrolls(on bool) {
	if on == w.replyScrolls {
		return
	}
	w.replyScrolls = on
	policy := gtk.PolicyExternal
	if on {
		policy = gtk.PolicyAutomatic
	}
	w.replyScroll.SetPolicy(gtk.PolicyNever, policy)
}

// replyHeight is the reply card's cap: shorter text sets its own height.
func replyHeight(expanded bool) int {
	if expanded {
		return replyOpen
	}
	return replyClosed
}

// setText sets a label only when its text changed, so stable content costs no layout.
func setText(l *gtk.Label, prev, next string) {
	if prev != next {
		l.SetText(next)
	}
}

func setVisible(w interface{ SetVisible(bool) }, prev, next bool) {
	if prev != next {
		w.SetVisible(next)
	}
}

// show applies s over prev, touching only what changed. The tree starts in the state the
// zero (hidden) scene implies, so the first show needs no special case.
func (w *widgets) show(prev, s layout.Scene) {
	if prev.StateClass != s.StateClass {
		if prev.StateClass != "" {
			w.capsule.RemoveCSSClass(prev.StateClass)
		}
		if s.StateClass != "" {
			w.capsule.AddCSSClass(s.StateClass)
		}
	}
	if prev.Shape != s.Shape {
		w.header.SetSizeRequest(-1, layout.HeaderHeight(s.Shape))
	}

	words := s.Stable != "" || s.Tentative != ""
	prevWords := prev.Stable != "" || prev.Tentative != ""
	prevTitle, title := layout.Title(prev), layout.Title(s)
	setVisible(w.label, !prevWords && prevTitle != "", !words && title != "")
	setVisible(w.words, prevWords, words)
	setText(w.label, prevTitle, title)
	w.setLead(layout.LeadFor(s))
	setText(w.stable, prev.Stable, s.Stable)
	setText(w.tentative, prev.Tentative, s.Tentative)
	setVisible(w.yolo, prev.Yolo, s.Yolo)
	setVisible(w.yoloIcon, prev.Yolo, s.Yolo)
	setVisible(w.count, prev.Count != "", s.Count != "")
	setText(w.count, prev.Count, s.Count)
	setVisible(w.halt, prev.Stop, s.Stop)
	setVisible(w.close, prev.Close, s.Close)

	setVisible(w.rows, prev.Shape == layout.Panel, s.Shape == layout.Panel)
	setVisible(w.notice, prev.Notice != "", s.Notice != "")
	setText(w.notice, prev.Notice, s.Notice)
	setVisible(w.takeover, prev.TakeoverOff, s.TakeoverOff)
	setVisible(w.errText, prev.Error != "", s.Error != "")
	setText(w.errText, prev.Error, s.Error)

	setVisible(w.paused, prev.Paused, s.Paused)
	setText(w.reason, prev.Reason, s.Reason)

	pa, a := prev.Approval, s.Approval
	setVisible(w.approval, prev.HasApproval, s.HasApproval)
	if pa.Title != a.Title {
		w.approvalTitle.SetText(layout.VisibleProse(a.Title))
	}
	setVisible(w.risk, pa.Risk != "", a.Risk != "")
	if pa.Risk != a.Risk {
		w.risk.SetText(layout.VisibleProse(a.Risk))
	}
	setVisible(w.how, pa.How != "", a.How != "")
	if pa.How != a.How {
		w.how.SetText(layout.VisibleProse(a.How))
	}
	setVisible(w.note, pa.Note != "", a.Note != "")
	if pa.Note != a.Note {
		w.note.SetText(layout.VisibleProse(a.Note))
	}
	setVisible(w.detailScroll, pa.Detail != "", a.Detail != "")
	if pa.Prose != a.Prose {
		w.wrapMarks.SetVisible(!a.Prose)
	}
	if pa.Detail != a.Detail {
		w.detail.SetText(layout.VisibleCommand(a.Detail))
		w.wrapMarks.QueueDraw()
	}
	if pa.ID != a.ID {
		w.rebuildAnswer(a.ID)
		// A new question starts at the beginning of its command.
		w.detailScroll.VAdjustment().SetValue(0)
		w.clip.VAdjustment().SetValue(0)
	}
	setVisible(w.answer, prev.HasApproval && pa.Enabled, s.HasApproval && a.Enabled)

	setVisible(w.replyBox, prev.Reply != "", s.Reply != "")
	setText(w.reply, prev.Reply, s.Reply)
	if s.Reply != "" && (prev.Reply == "" || prev.ReplyTurn != s.ReplyTurn) {
		// A new reply starts at its first line, wherever the last one was scrolled to.
		w.replyScroll.VAdjustment().SetValue(0)
	}
	if prev.Expanded != s.Expanded {
		w.setExpanded(s.Expanded)
	}

	setVisible(w.entry, prev.Entry, s.Entry)
	setVisible(w.hints, prev.Entry, s.Entry)
}

// yoloIconSize is a little under the text it stands beside.
const yoloIconSize = style.Space12

// setLead shows the dot field or an icon in the same drawing area, sized for the one it shows,
// so an icon sits on the rail the rows below start at.
func (w *widgets) setLead(l layout.Lead) {
	if l == w.lead {
		return
	}
	w.lead = l
	if l.Icon != "" {
		w.field.SetContentWidth(style.IconSize)
	} else {
		w.field.SetContentWidth(int(dots.Width))
	}
	// Without a mark there is no text either: the marker stands alone, evenly inset.
	w.leadBox.SetVisible(!l.None)
	if l.None {
		w.header.SetMarginEnd(style.RowInset)
	} else {
		w.header.SetMarginEnd(style.Space8)
	}
	w.field.QueueDraw()
}

// fitDetail lets the command's box show its vertical scrollbar only when the command is taller
// than the box: like the reply's, the scrollbar would hold a short one open (setReplyScrolls).
// width is the box's, its border included, and limit how
// tall it may be; it returns how tall it is.
func (w *widgets) fitDetail(width, limit int) (height int) {
	width -= 2 * layout.Border
	if w.wrapMarks.Visible() {
		width -= style.Space4
	}
	_, natural, _, _ := w.detail.Measure(gtk.OrientationVertical, max(1, width))
	w.detailLong = natural > limit
	policy := gtk.PolicyExternal
	if w.detailLong {
		policy = gtk.PolicyAutomatic
	}
	w.detailScroll.SetPolicy(gtk.PolicyNever, policy)
	// A panel that overflows would squeeze the box to a line or two.
	// GTK takes no minimum above the maximum, nor the other way round.
	w.detailScroll.SetMinContentHeight(-1)
	w.detailScroll.SetMaxContentHeight(limit)
	w.detailScroll.SetMinContentHeight(min(natural, limit))
	return min(natural, limit)
}

// rebuildAnswer gives each question its own Deny and Allow, bound to its ID. A press that
// began on the previous question's button can never be released as a click on these,
// because those widgets are gone; and these can only ever answer id.
func (w *widgets) rebuildAnswer(id string) {
	if id == w.answerID {
		return
	}
	w.answerID = id
	if w.deny != nil {
		w.answer.Remove(w.deny)
		w.answer.Remove(w.allow)
		w.deny, w.allow, w.unread = nil, nil, false
	}
	if id == "" {
		return
	}
	w.deny = button(copybook.Text(copybook.HUDDeny), false)
	w.allow = button(allowLabel(false), true)
	w.deny.ConnectClicked(func() { w.onAnswer(id, false) })
	w.allow.ConnectClicked(func() { w.onAnswer(id, true) })
	appendAnswer(w.answer, w.deny)
	appendAnswer(w.answer, w.allow)
	w.dimEarly(w.allow)
}

func allowLabel(unread bool) string {
	if unread {
		return copybook.Text(copybook.HUDAllowUnread)
	}
	return copybook.Text(copybook.HUDAllow)
}

// dimEarly shows allow dimmed while the model still ignores an allow. It is only a look: the
// button takes the press and the model decides, so Enter and the click behave alike.
func (w *widgets) dimEarly(allow *gtk.Button) {
	allow.AddCSSClass("fazai-early")
	coreglib.TimeoutAdd(uint(hudmodel.AllowDelay.Milliseconds()), func() bool {
		allow.RemoveCSSClass("fazai-early")
		return false
	})
}

func (w *widgets) setExpanded(expanded bool) {
	w.replyScroll.SetMaxContentHeight(replyHeight(expanded))
	label, a11y := copybook.HUDExpand, copybook.HUDA11yExpandReply
	if expanded {
		label, a11y = copybook.HUDCollapse, copybook.HUDA11yCollapseReply
	}
	w.expand.SetLabel(copybook.Text(label))
	accessibleLabel(&w.expand.Widget.Accessible, copybook.Text(a11y))
}

// hideAll puts every optional widget in the state the zero scene implies.
func (w *widgets) hideAll() {
	for _, c := range []interface{ SetVisible(bool) }{
		w.label, w.words, w.yolo, w.yoloIcon, w.count, w.halt, w.close, w.rows, w.notice, w.takeover, w.errText,
		w.paused, w.approval, w.risk, w.how, w.note, w.detailScroll, w.answer, w.replyBox, w.expand, w.entry, w.hints,
	} {
		c.SetVisible(false)
	}
	w.header.SetSizeRequest(-1, layout.HeaderHeight(layout.Hidden))
	w.setExpanded(false)
}

// expandable reports whether the reply overflows its collapsed lines at width. It lays the
// text out once, which GTK must do to show it anyway.
func (w *widgets) expandable(width int) bool {
	_, natural, _, _ := w.reply.Measure(gtk.OrientationVertical, max(1, width))
	return natural > replyClosed
}

// grows reports that next is prev's reply with text appended: the same turn, still
// streaming, longer. Deltas only append, so no text is compared.
func grows(prev, next layout.Scene) bool {
	return prev.Reply != "" && next.ReplyTurn == prev.ReplyTurn && !prev.ReplyFinal && !next.ReplyFinal &&
		len(next.Reply) >= len(prev.Reply)
}
