package winhud

import (
	"slices"

	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// The conversations window apart from the system: conversations.Pane says what is on the page, this
// keeps the native controls in line with it, lays them out and says what may use them. Windows and
// macOS add only the controls themselves (convOps).

type (
	convPart  = conversations.Part
	convRects [conversations.PartCount]pxRect
)

// convKind is the native control of a part.
type convKind uint8

const (
	convText    convKind = iota
	convTitle            // a heading
	convMessage          // read-only text that scrolls when it is long
	convButton
	convCheck
	convList // rows of two lines
	convStory
)

type convSpec struct {
	kind convKind
	tone convTone
}

type convTone uint8

const (
	convPlain convTone = iota
	convMuted
	convBad
)

// convSpecs is the control of each part. Muted and bad text say the same without their colour.
var convSpecs = [conversations.PartCount]convSpec{
	conversations.PartBack:       {kind: convButton},
	conversations.PartHeadline:   {kind: convTitle},
	conversations.PartNew:        {kind: convButton},
	conversations.PartNotice:     {kind: convMessage, tone: convBad},
	conversations.PartDismiss:    {kind: convButton},
	conversations.PartPartial:    {kind: convTitle},
	conversations.PartPartialWhy: {kind: convMessage},
	conversations.PartListStatus: {kind: convTitle},
	conversations.PartListWhy:    {kind: convMessage},
	conversations.PartListRetry:  {kind: convButton},
	conversations.PartList:       {kind: convList},
	conversations.PartTitle:      {kind: convTitle},
	conversations.PartMeta:       {kind: convText, tone: convMuted},
	conversations.PartDelete:     {kind: convButton},
	conversations.PartQuestion:   {kind: convText},
	conversations.PartCancel:     {kind: convButton},
	conversations.PartConfirm:    {kind: convButton},
	conversations.PartStatus:     {kind: convTitle},
	conversations.PartWhy:        {kind: convMessage},
	conversations.PartRetry:      {kind: convButton},
	conversations.PartFull:       {kind: convCheck},
	conversations.PartTranscript: {kind: convStory},
	conversations.PartStep:       {kind: convButton},
}

// convOps is a window's native controls, one for each part, on its UI thread.
type convOps interface {
	conversations.Doc
	// set has a part show s. It runs only for what changed, and never ends in an event.
	set(c convPart, s conversations.PartState)
	// fill gives the list its rows, unless they are nil, and selects one, or none with -1. It
	// scrolls nothing.
	fill(rows []conversations.Entry, selected int)
	// place moves the parts of page that show.
	place(at convRects, page conversations.Sheet)
	metrics() convMetrics
	size() (w, h int)
	// focused is the part with the keyboard, -1 for none. focus also has the list show its
	// selected row.
	focused() convPart
	focus(c convPart)
}

// convMetrics is what the layout needs to know of the system.
type convMetrics struct {
	sc   scale
	line int // the height of a line of text
	size func(c convPart, text string, width int) (w, h int)
}

const (
	convWidth, convHeight       = 880, 640
	convMinWidth, convMinHeight = 380, 360

	convMargin   = 16
	convGap      = 8
	convTitleMax = 2 // lines of a conversation's title
	convAskMax   = 3 // and of the question, whose buttons must stay in the window
	convWhyMax   = 3 // and of a notice, before it scrolls
	convRowPad   = 12
)

// layoutConvs places every part of page that shows, in a window of w by h. Titles too long for
// their place come back shorter, in cut.
func layoutConvs(page conversations.Sheet, w, h int, m convMetrics) (at convRects, cut map[convPart]string) {
	dev := m.sc.dev
	margin, gap := dev(convMargin), dev(convGap)
	buttonH := max(dev(plugCtlH), m.line+gap)
	cut = map[convPart]string{}
	shows := func(c convPart) bool { return !page.Parts[c].Hidden }
	text := func(c convPart) string { return page.Parts[c].Text }
	button := func(c convPart) int {
		tw, _ := m.size(c, text(c), 0)
		return max(dev(plugButtonW), tw+dev(plugPad))
	}
	put := func(c convPart, x, y, cw, ch int) { at[c] = pxRect{x, y, x + max(1, cw), y + max(1, ch)} }
	// write puts a text of at most lines lines, 0 for any, and returns where it ends.
	write := func(c convPart, x, y, cw, lines int) int {
		s := text(c)
		if _, th := m.size(c, s, cw); lines > 0 && th > lines*m.lineOf(c) {
			s = m.shorten(c, s, cw, lines)
			cut[c] = s
		}
		_, th := m.size(c, s, cw)
		put(c, x, y, cw, th)
		return y + th
	}
	// message puts a text that scrolls beyond convWhyMax lines.
	message := func(c convPart, x, y, cw int) int {
		_, th := m.size(c, text(c), cw)
		th = min(max(th, m.line), convWhyMax*m.line)
		put(c, x, y, cw, th)
		return y + th
	}

	// The header: Back, the title, New conversation.
	x, y, right := margin, margin, w-margin
	if shows(conversations.PartBack) {
		bw := button(conversations.PartBack)
		put(conversations.PartBack, x, y, bw, buttonH)
		x += bw + gap
	}
	bw := button(conversations.PartNew)
	put(conversations.PartNew, right-bw, y, bw, buttonH)
	put(conversations.PartHeadline, x, y+(buttonH-m.lineOf(conversations.PartHeadline))/2, right-bw-gap-x, m.lineOf(conversations.PartHeadline))
	y += buttonH + gap

	if shows(conversations.PartNotice) {
		bw := button(conversations.PartDismiss)
		put(conversations.PartDismiss, right-bw, y, bw, buttonH)
		y = max(message(conversations.PartNotice, margin, y, right-bw-gap-margin), y+buttonH) + gap
	}
	if shows(conversations.PartPartial) {
		y = write(conversations.PartPartial, margin, y, right-margin, 1)
		if shows(conversations.PartPartialWhy) {
			y = message(conversations.PartPartialWhy, margin, y, right-margin)
		}
		y += gap
	}

	// status puts a text in place of a list or a transcript, with its reason and a way on.
	bottom := h - margin
	status := func(c, why, retry convPart, x, cw int) {
		if !shows(c) {
			return
		}
		to := write(c, x, y, cw, 0)
		if shows(why) {
			to = message(why, x, to+gap/2, cw)
		}
		if shows(retry) {
			put(retry, x, to+gap, button(retry), buttonH)
		}
	}

	left, listW := margin, conversations.Split(logical(w, m.sc))
	if listW > 0 {
		lw := dev(listW)
		if shows(conversations.PartList) {
			put(conversations.PartList, margin, y, lw, bottom-y)
		}
		status(conversations.PartListStatus, conversations.PartListWhy, conversations.PartListRetry, margin, lw)
		left = margin + lw + margin
	} else {
		if shows(conversations.PartList) {
			put(conversations.PartList, margin, y, right-margin, bottom-y)
		}
		status(conversations.PartListStatus, conversations.PartListWhy, conversations.PartListRetry, margin, right-margin)
	}

	if shows(conversations.PartTitle) {
		tw := right - left
		to := y
		if shows(conversations.PartDelete) {
			bw := button(conversations.PartDelete)
			put(conversations.PartDelete, right-bw, y, bw, buttonH)
			tw -= bw + gap
			to += buttonH
		}
		y = max(to, write(conversations.PartMeta, left, write(conversations.PartTitle, left, y, tw, convTitleMax), tw, 1)) + gap
	}
	if shows(conversations.PartQuestion) {
		y = write(conversations.PartQuestion, left, y, right-left, convAskMax) + gap
		x := right
		for _, c := range []convPart{conversations.PartConfirm, conversations.PartCancel} {
			bw := button(c)
			put(c, x-bw, y, bw, buttonH)
			x -= bw + gap
		}
		y += buttonH + gap
	}
	status(conversations.PartStatus, conversations.PartWhy, conversations.PartRetry, left, right-left)
	if shows(conversations.PartFull) {
		// The step's button is at the right, with room kept for it: nothing moves when it comes.
		bw := 0
		for _, k := range []copybook.Key{copybook.ConversationsShowMore, copybook.ConversationsShowLess} {
			tw, _ := m.size(conversations.PartStep, copybook.Text(k), 0)
			bw = max(bw, dev(plugButtonW), tw+dev(plugPad))
		}
		if shows(conversations.PartStep) {
			put(conversations.PartStep, right-bw, y, bw, buttonH)
		}
		most := right - bw - gap - left
		mark := dev(plugMark)
		tw, _ := m.size(conversations.PartFull, text(conversations.PartFull), 0)
		tw = min(tw+mark, most)
		_, th := m.size(conversations.PartFull, text(conversations.PartFull), max(1, tw-mark))
		th = max(th, dev(plugMarkH))
		rowH := max(th, buttonH)
		put(conversations.PartFull, left, y+(rowH-th)/2, tw, th)
		y += rowH + gap
	}
	if shows(conversations.PartTranscript) {
		put(conversations.PartTranscript, left, y, right-left, bottom-y)
	}
	return at, cut
}

func logical(px int, sc scale) int { return px * baseDPI / sc.dpi }

func (m convMetrics) lineOf(c convPart) int {
	_, h := m.size(c, "Ag", 0)
	return max(h, 1)
}

// shorten is as much of a text as fits in lines of width, with "…" after it.
func (m convMetrics) shorten(c convPart, text string, width, lines int) string {
	runes, most := []rune(text), lines*m.lineOf(c)
	lo, hi := 0, len(runes)
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if _, h := m.size(c, string(runes[:mid])+"…", width); h <= most {
			lo = mid
		} else {
			hi = mid
		}
	}
	return string(runes[:lo]) + "…"
}

// convForm is the page in one window.
type convForm struct {
	pane   *conversations.Pane
	ops    convOps
	access pluginAccess

	known   bool // the controls show page
	page    conversations.Sheet
	at      convRects
	w, h    int
	version uint64 // moves when a button, a checkbox or the question changes
	busy    bool
	again   bool
}

func newConvForm(pane *conversations.Pane, ops convOps, a pluginAccess) *convForm {
	return &convForm{pane: pane, ops: ops, access: a}
}

// sync brings the controls in line with the page. It is safe to call from anywhere on the UI
// thread, also while it runs.
func (f *convForm) sync() {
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

func (f *convForm) syncOnce() {
	w, h := f.ops.size()
	m := f.ops.metrics()
	f.pane.SetCompact(conversations.Split(logical(w, m.sc)) == 0)
	f.pane.SyncText(f.ops)
	page := f.pane.Page()
	had, want := f.ops.focused(), f.pane.TakeFocus()
	if want < 0 && had >= 0 && !usablePart(page, had) {
		want = f.pane.Heir(page, had)
	}
	at, cut := layoutConvs(page, w, h, m)
	for c, s := range cut {
		page.Parts[c].Text = s
	}
	rows := page.Entries
	if f.known && slices.Equal(rows, f.page.Entries) {
		rows = nil
	} else if rows == nil {
		rows = []conversations.Entry{}
	}
	// What appears is in place before it shows, and what goes is gone before the rest moves there.
	for _, showing := range []bool{false, true} {
		if showing && (!f.known || at != f.at || w != f.w || h != f.h) {
			f.ops.place(at, page)
		}
		for c, s := range page.Parts {
			if s.Hidden != showing && (!f.known || s != f.page.Parts[c]) {
				f.ops.set(convPart(c), s)
				if k := convSpecs[c].kind; k == convButton || k == convCheck || convPart(c) == conversations.PartQuestion {
					f.version++
				}
			}
		}
	}
	if rows != nil || !f.known || page.Selected != f.page.Selected {
		f.ops.fill(rows, page.Selected)
	}
	f.known, f.page, f.at, f.w, f.h = true, page, at, w, h
	if want >= 0 && usablePart(page, want) {
		f.ops.focus(want)
	}
}

// refused has the controls show the page again after one changed by itself.
func (f *convForm) refused(c convPart) {
	if c == conversations.PartList {
		f.ops.fill(nil, f.page.Selected)
	} else if c == conversations.PartFull {
		f.ops.set(c, f.page.Parts[c])
	}
}

func usablePart(p conversations.Sheet, c convPart) bool { return !p.Parts[c].Hidden && !p.Parts[c].Off }

// may reports whether an action on a part counts; see pluginAccess.
func (f *convForm) may(c convPart, real bool) bool {
	return f.known && usablePart(f.page, c) && f.access.may(real, false)
}

// click is a button pressed, or a checkbox turned on or off.
func (f *convForm) click(c convPart, on, real bool) {
	if f.may(c, real) {
		f.pane.Click(c, on)
	}
	f.sync()
	f.refused(c)
}

// pick is a row of the list selected.
func (f *convForm) pick(row int, real bool) {
	if f.may(conversations.PartList, real) {
		f.pane.Pick(row)
	}
	f.sync()
	f.refused(conversations.PartList)
}

// open is a row clicked, or Enter on it.
func (f *convForm) open(real bool) {
	if f.may(conversations.PartList, real) {
		f.pane.Read()
	}
	f.sync()
}

// remove is the Delete key on a row, which only asks.
func (f *convForm) remove(real bool) {
	if f.may(conversations.PartList, real) {
		f.pane.AskDelete()
	}
	f.sync()
}

// link is a press on the transcript, or Enter at a place in it.
func (f *convForm) link(at int, real bool) {
	if f.may(conversations.PartTranscript, real) {
		f.pane.Link(at)
	}
	f.sync()
}

// escape takes one step back and reports whether there was one.
func (f *convForm) escape() bool {
	ok := f.access.open() && f.pane.Escape()
	f.sync()
	return ok
}
