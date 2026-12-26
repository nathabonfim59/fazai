package conversations

import (
	"slices"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	hudtext "github.com/nathabonfim59/fazai/internal/ui/hud/layout"
)

// Part is one control of the page in a window of native controls. They are always the same ones,
// in the order of the Tab key; what doesn't apply is hidden.
type Part int

const (
	PartBack Part = iota
	PartHeadline
	PartNew
	PartNotice // what happened to a delete
	PartDismiss
	PartPartial // some conversations couldn't be read
	PartPartialWhy
	PartListStatus // in place of the rows
	PartListWhy
	PartListRetry
	PartList
	PartTitle
	PartMeta
	PartDelete
	PartQuestion
	PartCancel
	PartConfirm
	PartStatus // in place of the transcript
	PartWhy
	PartRetry
	PartFull // shows every step in full
	PartTranscript
	PartStep // opens or closes the step the user is at
	PartCount
)

// PartState is what a part shows. Every word in it is safe to show as plain text.
type PartState struct {
	Text            string
	Name            string // for assistive technology, when Text isn't enough by itself
	Hint            string // what it does, for assistive technology alone
	Hidden, Off, On bool
}

// Entry is a row of the list.
type Entry struct {
	Title, When, Meta string
	Off               bool // it is being deleted
}

// Spoken is the row for assistive technology.
func (e Entry) Spoken() string {
	return strings.Join(slices.DeleteFunc([]string{e.Title, e.Meta, e.When}, func(s string) bool { return s == "" }), ", ")
}

// Sheet is everything but the transcript.
type Sheet struct {
	Parts    [PartCount]PartState
	Entries  []Entry
	Selected int // of Entries, -1 for none
}

// Split is how wide the list is beside the transcript in a page of width logical pixels, or 0 when
// there is room for one of them at a time.
func Split(width int) int {
	if layoutFor(width, layoutCompact) == layoutCompact {
		return 0
	}
	return listWidth(width)
}

// Pane is the page for a window of native controls: it says what they show and takes what the user
// does with them. It is confined to the window's UI thread.
type Pane struct {
	model   *Model
	text    *Transcript
	now     func() time.Time
	after   func(time.Duration, func()) (stop func())
	changed func()

	closed  bool
	armed   string // the question last seen, to give Cancel the focus once
	compact bool
	front   bool // compact: the transcript is in front of the list
	focus   Part // to focus once, or -1
	caret   int  // the user's place in the text, as of the last SyncText
	step    int  // the step with more to show there, by message, or -1
	tick    func()
	up      bool
}

// NewPane builds the page. post runs a function on the UI thread later and reports whether it will;
// changed says that the page or the transcript has something new. Sync has the transcript follow.
func NewPane(ctl core.Controller, post func(func()) bool, changed func()) *Pane {
	p := &Pane{now: time.Now, changed: changed, focus: -1, step: -1}
	p.after = func(d time.Duration, fn func()) func() {
		t := time.AfterFunc(d, func() { post(fn) })
		return func() { t.Stop() }
	}
	p.text = newTranscript(func(fn func()) {
		post(func() {
			if !p.closed {
				fn()
			}
		})
	}, changed)
	p.model = NewModel(ctl, Options{Post: post, Notify: p.render, CurrentID: ctl.Status().Conversation.ID, Previews: true})
	return p
}

// Open reads the history, and keeps the times current until Hide.
func (p *Pane) Open() {
	if p.closed {
		return
	}
	p.up = true
	if p.tick == nil {
		p.arm()
	}
	p.model.Refresh()
	p.changed()
}

func (p *Pane) arm() {
	p.tick = p.after(retimeEvery, func() {
		p.tick = nil
		if p.up && !p.closed {
			p.changed()
			p.arm()
		}
	})
}

// Hide stops the clock.
func (p *Pane) Hide() {
	p.up = false
	if p.tick != nil {
		p.tick()
		p.tick = nil
	}
}

// Close ends the page for good; what is still being read is dropped.
func (p *Pane) Close() {
	p.Hide()
	p.closed = true
	p.model.Close()
}

// Apply hands the page a controller event. Only the ones that change the history read anything.
func (p *Pane) Apply(ev core.Event) { p.model.Apply(ev) }

func (p *Pane) render() {
	v := p.model.View()
	if v.Delete.ArmedID != p.armed {
		p.armed = v.Delete.ArmedID
		if p.armed != "" {
			p.focus = PartCancel // the safe choice: Enter alone never deletes
		}
	}
	if v.SelectedID == "" && p.front {
		p.front, p.focus = false, PartList
	}
	p.changed()
}

// SetCompact says whether there is room for one of the list and the transcript only.
func (p *Pane) SetCompact(on bool) { p.compact = on }

// TakeFocus is the part that has to get the focus now, once, or -1.
func (p *Pane) TakeFocus() Part {
	f := p.focus
	p.focus = -1
	return f
}

// Heir is where the focus goes when had can't have it any more: the first usable part that makes
// sense after it, or -1.
func (p *Pane) Heir(page Sheet, had Part) Part {
	next := []Part{PartList, PartListRetry, PartBack, PartNew}
	switch had {
	case PartCancel, PartConfirm:
		next = append([]Part{PartDelete, PartBack}, next...)
	case PartFull, PartStep:
		next = append([]Part{PartTranscript}, next...)
	}
	for _, c := range next {
		if s := page.Parts[c]; !s.Hidden && !s.Off {
			return c
		}
	}
	return -1
}

// Click is a button or checkbox used.
func (p *Pane) Click(c Part, on bool) {
	if p.closed {
		return
	}
	v := p.model.View()
	switch c {
	case PartBack:
		p.back()
	case PartNew:
		p.model.NewConversation()
	case PartDismiss:
		p.model.DismissNotice()
	case PartListRetry:
		p.model.Refresh()
	case PartRetry:
		p.model.Select(v.Detail.ID)
	case PartDelete:
		p.model.RequestDelete(v.Detail.ID)
	case PartCancel:
		p.model.CancelDelete()
	case PartConfirm:
		p.model.ConfirmDelete(v.Delete.ArmedID)
	case PartFull:
		p.text.openAll(on)
		p.changed()
	case PartStep:
		if i := p.step; i >= 0 && i < len(p.text.shown) && hasMore(p.text.shown[i]) {
			p.text.flip(i)
			p.changed()
		}
	}
}

// Pick selects a row. One being deleted can't be: going there from another row goes on past it, or
// stays when there is none.
func (p *Pane) Pick(row int) {
	v := p.model.View()
	if p.closed || row < 0 || row >= len(v.Rows) {
		return
	}
	step := 1
	if at := slices.IndexFunc(v.Rows, func(r Row) bool { return r.Selected }); row < at {
		step = -1
	}
	for ; row >= 0 && row < len(v.Rows); row += step {
		if p.model.Select(v.Rows[row].ID) {
			return
		}
	}
}

// Read brings the selected conversation forward where only one of the two is shown.
func (p *Pane) Read() {
	if p.closed || !p.compact || p.front || p.model.View().SelectedID == "" {
		return
	}
	p.front, p.focus = true, PartBack
	p.changed()
}

// AskDelete asks about the selected row. The question is beside the transcript, which comes forward.
func (p *Pane) AskDelete() {
	if p.closed || !p.model.RequestDelete(p.model.View().SelectedID) {
		return
	}
	p.front = p.compact
	p.changed()
}

// Escape takes one step back and reports whether there was one.
func (p *Pane) Escape() bool {
	switch {
	case p.closed:
		return false
	case p.model.View().Delete.ArmedID != "":
		p.model.CancelDelete()
	case p.compact && p.front:
		p.back()
	default:
		return false
	}
	return true
}

func (p *Pane) back() {
	if !p.front {
		return
	}
	p.front, p.focus = false, PartList
	p.model.CancelDelete() // the question is in what is being left
	p.changed()
}

// Link is a press on the transcript at a place in its text: "Show more" or "Show less" of a step.
// Anywhere on it counts for the keyboard, whose caret is hard to put on a word.
func (p *Pane) Link(at int) {
	if !p.closed && p.text.toggle(at) {
		p.changed()
	}
}

// CaretMoved is the user going to another place in the text.
func (p *Pane) CaretMoved(at int) {
	if !p.closed && p.text.stepAt(at) != p.step {
		p.changed()
	}
}

// IsLink reports whether a place in the text is on what looks like a link.
func (p *Pane) IsLink(at int) bool { return p.text.link(at, p.now()) }

// Recolour has the text written again, after the colours of a Doc's inks changed.
func (p *Pane) Recolour() {
	p.text.stale = len(p.text.shown)
	p.text.changed()
}

// SyncText brings doc, which only the pane writes to, in line with the conversation.
func (p *Pane) SyncText(doc Doc) {
	d := p.model.View().Detail
	switch {
	case p.closed:
	case d.State == DetailReady:
		p.text.show(doc, d.ID, d.Messages, p.now())
	case d.ID != p.text.id || d.State != DetailLoading:
		p.text.show(doc, d.ID, nil, p.now())
	}
	p.caret = doc.Caret()
}

// Sheet is the page as it is now. Call SyncText first.
func (p *Pane) Page() Sheet {
	v, now := p.model.View(), p.now()
	page := Sheet{Selected: -1}
	set := func(c Part, text string, show bool) *PartState {
		s := &page.Parts[c]
		s.Text, s.Hidden = visibleText(text), !show || text == ""
		return s
	}
	say := func(c Part, k copybook.Key, show bool) *PartState { return set(c, copybook.Text(k), show) }
	list, detail := !p.compact || !p.front, !p.compact || p.front

	say(PartBack, copybook.ConversationsBack, p.compact && p.front)
	say(PartHeadline, copybook.ConversationsTitle, true)
	say(PartNew, copybook.ConversationsNew, true)
	set(PartNotice, v.Notice, true)
	say(PartDismiss, copybook.ConversationsDismiss, v.Notice != "")
	title, why := listNotice(v)
	set(PartPartial, title, true)
	set(PartPartialWhy, why, true)

	title, why = listStatus(v)
	set(PartListStatus, title, list)
	set(PartListWhy, why, list)
	say(PartListRetry, copybook.ConversationsRetry, list && v.List == ListFailed)
	page.Parts[PartList] = PartState{Text: copybook.Text(copybook.ConversationsTitle), Hidden: !list || len(v.Rows) == 0}
	for i, r := range v.Rows {
		t := rowLabels(r, now)
		page.Entries = append(page.Entries, Entry{Title: oneLine(t.title), When: t.when, Meta: oneLine(t.meta), Off: t.busy})
		if r.Selected {
			page.Selected = i
		}
	}

	d := v.Detail
	has := detail && d.ID != ""
	armed := has && v.Delete.ArmedID == d.ID
	if has {
		set(PartTitle, oneLine(titleOr(d.Title)), true)
		set(PartMeta, detailMeta(d, now), true)
	} else {
		page.Parts[PartTitle].Hidden, page.Parts[PartMeta].Hidden = true, true
	}
	del := copybook.ConversationsDelete
	if v.Delete.PendingID != "" && v.Delete.PendingID == d.ID {
		del = copybook.ConversationsDeleting
	}
	say(PartDelete, del, has && !armed).Off = v.Delete.PendingID != ""
	set(PartQuestion, copybook.ConversationsConfirmDelete(oneLine(d.Title)), armed)
	say(PartCancel, copybook.ConversationsCancel, armed)
	say(PartConfirm, copybook.ConversationsDelete, armed)

	title, why = detailStatus(v, p.text.id == d.ID && len(p.text.shown) > 0)
	set(PartStatus, title, detail)
	set(PartWhy, why, detail)
	say(PartRetry, copybook.ConversationsRetry, detail && d.State == DetailFailed)
	long, open := p.text.long()
	say(PartFull, copybook.ConversationsFull, has && long).On = open
	page.Parts[PartTranscript] = PartState{Text: copybook.Text(copybook.ConversationsTranscript), Hidden: !has || len(p.text.shown) == 0}
	if long {
		page.Parts[PartTranscript].Hint = copybook.Text(copybook.ConversationsTranscriptHint)
	}
	if p.step = -1; !page.Parts[PartTranscript].Hidden {
		p.step = p.text.stepAt(p.caret)
	}
	if p.step >= 0 {
		k := copybook.ConversationsShowMore
		if p.text.open[p.step] {
			k = copybook.ConversationsShowLess
		}
		say(PartStep, k, true).Name = copybook.ConversationsStepA11y(k, oneLine(stepLabels(p.text.shown[p.step].Step).title))
	} else {
		page.Parts[PartStep].Hidden = true
	}
	return page
}

// oneLine is text of the user's or an agent's on one line, with nothing hidden in it.
func oneLine(s string) string { return hudtext.VisibleProse(strings.Join(strings.Fields(s), " ")) }

// visibleText keeps the lines of a text.
func visibleText(s string) string {
	return hudtext.VisibleProse(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
}
