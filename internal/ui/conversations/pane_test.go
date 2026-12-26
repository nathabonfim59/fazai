package conversations

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/nathabonfim59/fazai/internal/core"
)

type paneCtl struct {
	core.Controller
	*fakeSource
	current string
}

func (c paneCtl) Conversations() ([]core.ConversationInfo, error) {
	return c.fakeSource.Conversations()
}
func (c paneCtl) LoadConversation(id string) (core.Conversation, error) {
	return c.fakeSource.LoadConversation(id)
}
func (c paneCtl) DeleteConversation(id string) error { return c.fakeSource.DeleteConversation(id) }
func (c paneCtl) NewConversation()                   { c.fakeSource.NewConversation() }
func (c paneCtl) Status() core.Status {
	return core.Status{Conversation: core.Conversation{ID: c.current}}
}

// paneRig has the test as UI thread.
type paneRig struct {
	t     *testing.T
	p     *Pane
	src   *fakeSource
	doc   *fakeDoc
	posts chan func()
	now   time.Time
	ticks []func()
}

func newPaneRig(t *testing.T, src *fakeSource) *paneRig {
	r := &paneRig{t: t, src: src, doc: &fakeDoc{}, posts: make(chan func(), 256), now: base}
	r.p = NewPane(paneCtl{fakeSource: src, current: "a"}, func(fn func()) bool { r.posts <- fn; return true }, func() {})
	r.p.now = func() time.Time { return r.now }
	r.p.after = func(_ time.Duration, fn func()) func() {
		r.ticks = append(r.ticks, fn)
		return func() { r.ticks = nil }
	}
	t.Cleanup(r.p.Close)
	r.p.Open()
	return r
}

func (r *paneRig) page() Sheet { r.p.SyncText(r.doc); return r.p.Page() }

func (r *paneRig) until(what string, ok func(Sheet) bool) Sheet {
	r.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if page := r.page(); ok(page) {
			return page
		}
		select {
		case fn := <-r.posts:
			fn()
		case <-deadline:
			r.t.Fatalf("never happened: %s", what)
		}
	}
}

func (r *paneRig) ready() Sheet {
	r.t.Helper()
	return r.until("the page", func(p Sheet) bool {
		return !p.Parts[PartTranscript].Hidden && len(p.Entries) > 1 && p.Entries[1].Meta != "1 turn"
	})
}

func shows(p Sheet, c Part) bool { return !p.Parts[c].Hidden }

func TestPaneShowsTheListAndTheSelectedConversation(t *testing.T) {
	src := newSource()
	src.list[1].Title = "Mid\u202edle\nof it"
	r := newPaneRig(t, src)
	if p := r.page(); p.Parts[PartListStatus].Text != "Loading conversations…" || shows(p, PartList) {
		t.Errorf("before the first answer: %+v", p.Parts[PartListStatus])
	}
	p := r.ready()
	want := []Entry{{Title: "Newest", When: "now", Meta: "Current conversation · 1 turn"}, {Title: "Mid\ufffddle of it", When: "1h ago", Meta: "Done: b"}, {Title: "Oldest", When: "2h ago"}}
	if !slices.Equal(p.Entries[:2], want[:2]) || p.Entries[2].Title != "Oldest" || p.Selected != 0 {
		t.Errorf("rows %+v, selected %d", p.Entries, p.Selected)
	}
	if got := p.Entries[1].Spoken(); got != "Mid\ufffddle of it, Done: b, 1h ago" {
		t.Errorf("a row is read as %q", got)
	}
	if !strings.HasPrefix(p.Parts[PartMeta].Text, "Current conversation") || !strings.Contains(r.doc.String(), "Done: a") {
		t.Errorf("detail %+v\n%s", p.Parts[PartMeta], r.doc)
	}
	for _, c := range []Part{PartBack, PartNotice, PartDismiss, PartPartial, PartListRetry, PartQuestion, PartCancel, PartConfirm, PartRetry, PartFull} {
		if shows(p, c) {
			t.Errorf("part %d shows %+v", c, p.Parts[c])
		}
	}
	r.p.Pick(2)
	p = r.until("the oldest", func(p Sheet) bool { return strings.Contains(r.doc.String(), "Done: c") })
	if p.Selected != 2 || !strings.HasPrefix(p.Parts[PartMeta].Text, "Archived") {
		t.Errorf("selected %d, %q", p.Selected, p.Parts[PartMeta].Text)
	}
	r.now = base.Add(time.Hour)
	if len(r.ticks) != 1 {
		t.Fatalf("%d clocks run", len(r.ticks))
	}
	if p := r.page(); p.Entries[0].When != "1h ago" {
		t.Errorf("an hour later the newest is from %q", p.Entries[0].When)
	}
	r.p.Hide()
	if r.ticks != nil {
		t.Error("the clock runs on while the window is hidden")
	}
	r.p.Click(PartNew, false)
	if src.count("new") != 1 {
		t.Error("New conversation did nothing")
	}
}

func TestPaneDeletesOnlyAfterAQuestion(t *testing.T) {
	r := newPaneRig(t, newSource())
	r.ready()
	r.p.Pick(1)
	r.p.Click(PartConfirm, false)
	r.p.AskDelete()
	p := r.page()
	if r.src.has("delete") || !shows(p, PartQuestion) || shows(p, PartDelete) || r.p.TakeFocus() != PartCancel || r.p.TakeFocus() != -1 {
		t.Fatalf("the question: %+v", p.Parts[PartQuestion])
	}
	if !r.p.Escape() || shows(r.page(), PartQuestion) || r.p.Escape() {
		t.Error("Esc doesn't take the question back, once")
	}
	r.p.Click(PartDelete, false)
	r.p.Pick(2) // drops the question
	if shows(r.page(), PartQuestion) {
		t.Error("the question stays for another conversation")
	}
	r.p.Pick(1)
	r.p.Click(PartDelete, false)
	r.p.Click(PartConfirm, false)
	p = r.page()
	if !p.Parts[PartDelete].Off || p.Parts[PartDelete].Text != "Deleting…" || !p.Entries[1].Off {
		t.Errorf("while it is deleted: %+v %+v", p.Parts[PartDelete], p.Entries[1])
	}
	if h := r.p.Heir(p, PartConfirm); h != PartList {
		t.Errorf("the focus goes to part %d", h)
	}
	// The arrow keys go on past the row being deleted.
	r.p.Pick(2)
	r.p.Pick(1)
	if p := r.page(); p.Selected != 0 {
		t.Errorf("selected %d", p.Selected)
	}
	p = r.until("the row gone", func(p Sheet) bool { return len(p.Entries) == 2 })
	if r.src.count("delete:b") != 1 {
		t.Errorf("calls %q", r.src.calls)
	}
}

func TestPaneShowsOneOfTheTwoWhereThereIsNoRoom(t *testing.T) {
	r := newPaneRig(t, newSource())
	r.p.SetCompact(true)
	p := r.until("the list", func(p Sheet) bool { return shows(p, PartList) })
	if shows(p, PartTitle) || shows(p, PartTranscript) || shows(p, PartBack) {
		t.Error("the transcript shows beside the list")
	}
	r.p.Pick(1)
	if shows(r.page(), PartTitle) {
		t.Error("selecting alone opens it")
	}
	r.p.Read()
	p = r.page()
	if shows(p, PartList) || !shows(p, PartBack) || !shows(p, PartTitle) || r.p.TakeFocus() != PartBack {
		t.Error("the transcript isn't in front")
	}
	r.p.Click(PartDelete, false)
	if !r.p.Escape() || !r.p.Escape() || r.p.Escape() {
		t.Error("Esc doesn't go back in two steps")
	}
	if p := r.page(); !shows(p, PartList) || r.p.TakeFocus() != PartList {
		t.Error("back isn't the list")
	}
	// Delete on a row brings its question forward.
	r.p.AskDelete()
	if p := r.page(); !shows(p, PartQuestion) || r.p.TakeFocus() != PartCancel {
		t.Error("the question is out of sight")
	}
	r.p.Click(PartConfirm, false)
	if h := r.p.Heir(r.page(), PartConfirm); h != PartBack {
		t.Errorf("the focus goes to part %d", h)
	}
	r.until("the list again", func(p Sheet) bool { return shows(p, PartList) && len(p.Entries) == 2 })
}

func TestPaneSaysWhatWentWrong(t *testing.T) {
	src := newSource()
	src.delErr = errors.New("it is busy")
	src.listErr = errors.New("bad.json: no")
	delete(src.convs, "c")
	r := newPaneRig(t, src)
	p := r.ready()
	if !shows(p, PartPartial) || p.Parts[PartPartialWhy].Text != "bad.json: no" || shows(p, PartListRetry) {
		t.Errorf("a partial list says %+v", p.Parts[PartPartialWhy])
	}
	r.p.Pick(2)
	p = r.until("the failure", func(p Sheet) bool { return shows(p, PartRetry) })
	if p.Parts[PartWhy].Text != "no such conversation" || shows(p, PartTranscript) {
		t.Errorf("it says %+v", p.Parts[PartWhy])
	}
	src.mu.Lock()
	src.convs["c"] = conv("c", "Oldest")
	src.mu.Unlock()
	r.p.Click(PartRetry, false)
	if h := r.p.Heir(r.page(), PartRetry); h != PartList {
		t.Errorf("the focus goes to part %d", h)
	}
	r.until("the second try", func(p Sheet) bool { return shows(p, PartTranscript) })
	r.p.Click(PartDelete, false)
	r.p.Click(PartConfirm, false)
	p = r.until("the refusal", func(p Sheet) bool { return shows(p, PartNotice) })
	if !strings.Contains(p.Parts[PartNotice].Text, "it is busy") {
		t.Errorf("it says %q", p.Parts[PartNotice].Text)
	}
	r.p.Click(PartDismiss, false)
	if p := r.page(); shows(p, PartNotice) || shows(p, PartDismiss) {
		t.Error("the notice stays")
	}

	src = newSource()
	src.list, src.listErr = nil, errors.New("disk")
	r = newPaneRig(t, src)
	p = r.until("the failed list", func(p Sheet) bool { return shows(p, PartListRetry) })
	if p.Parts[PartListWhy].Text != "disk" || shows(p, PartPartial) || shows(p, PartStatus) {
		t.Errorf("a failed list says %+v", p.Parts[PartListWhy])
	}
}

// Not every system can mark "Show more" as a link, so the text itself says what Enter does.
func TestPaneSaysHowToOpenAStep(t *testing.T) {
	src := newSource()
	c := src.convs["b"]
	c.Messages = append(c.Messages, did(core.StepOK, "Ran it", strings.Repeat("a line\n", 9), ""))
	src.convs["b"] = c
	r := newPaneRig(t, src)
	if got := r.ready().Parts[PartTranscript].Hint; got != "" {
		t.Errorf("with nothing to open it says %q", got)
	}
	r.p.Pick(1)
	r.until("the step's hint", func(p Sheet) bool { return strings.Contains(p.Parts[PartTranscript].Hint, "Enter") })
}

// The step the user is at has a button of its own, which stays with it.
func TestPaneHasAButtonForTheStepAtTheCaret(t *testing.T) {
	src := newSource()
	c := src.convs["a"]
	long := strings.Repeat("a line\n", 9) + "the last"
	c.Messages = append(c.Messages, did(core.StepOK, "Ran\nit", long, ""), did(core.StepOK, "Ran more", long, ""))
	src.convs["a"] = c
	r := newPaneRig(t, src)
	if p := r.ready(); shows(p, PartStep) {
		t.Errorf("at the top there is a button %+v", p.Parts[PartStep])
	}
	at := func(what string) int {
		text := r.doc.String()
		return len(utf16.Encode([]rune(text[:strings.Index(text, what)])))
	}
	r.doc.caret = at("Ran it") + 2
	r.p.CaretMoved(r.doc.caret)
	p := r.page()
	if b := p.Parts[PartStep]; b.Hidden || b.Text != "Show more" || b.Name != "Show more: Ran it" {
		t.Fatalf("on the first step the button is %+v", b)
	}
	r.p.Click(PartStep, false)
	if b := r.page().Parts[PartStep]; b.Text != "Show less" || b.Name != "Show less: Ran it" || strings.Count(r.doc.String(), "the last") != 1 {
		t.Errorf("after a press the button is %+v", b)
	}
	r.doc.caret = at("Ran more")
	if b := r.page().Parts[PartStep]; b.Name != "Show more: Ran more" {
		t.Errorf("on the second step it is %+v", b)
	}
	// Ctrl+End goes past the last character, and is still at the last step.
	r.doc.caret = at("Ran more")
	r.page()
	r.doc.caret = len(utf16.Encode([]rune(r.doc.String())))
	r.p.CaretMoved(r.doc.caret)
	if b := r.page().Parts[PartStep]; b.Hidden || b.Name != "Show more: Ran more" {
		t.Errorf("at the very end it is %+v", b)
	}
	r.doc.caret = 0
	p = r.page()
	if shows(p, PartStep) || r.p.Heir(p, PartStep) != PartTranscript {
		t.Error("away from the steps the button stays, or its focus goes elsewhere than the text")
	}
	r.p.Click(PartStep, false)
	if r.page(); strings.Count(r.doc.String(), "the last") != 1 {
		t.Error("a button that isn't there opened a step")
	}
}
