package winhud

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
)

// convCtl is a controller with a history the test sets.
type convCtl struct {
	core.Controller
	mu    sync.Mutex
	st    core.Status
	list  []core.Conversation // newest first; the first is the current one
	slow  chan struct{}       // when set, reading waits for it
	calls []string
}

var convNow = time.Now()

func convMessage3(n int, title string) core.Conversation {
	id := fmt.Sprint("c", n)
	at := convNow.Add(-time.Duration(n) * time.Hour)
	return core.Conversation{ID: id, Title: title, Started: at, Updated: at, Messages: []core.Message{
		{Role: core.RoleUser, Text: title, At: at},
		{Role: core.RoleStep, At: at, Step: &core.Step{ID: id, Title: "Looked at the screen", Status: core.StepOK, End: at}},
		{Role: core.RoleAssistant, Text: "Finished " + id, At: at},
	}}
}

func newConvCtl() *convCtl {
	return &convCtl{st: core.Status{State: core.StateIdle, Conversation: core.Conversation{ID: "c0"}, Settings: core.DefaultSettings()},
		list: []core.Conversation{convMessage3(0, "Rename the photos"), convMessage3(1, "Book a table"), convMessage3(2, "Find the invoice")}}
}

func (c *convCtl) Status() core.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

func (c *convCtl) Settings() core.Settings { return c.Status().Settings }

func (c *convCtl) wait() {
	c.mu.Lock()
	slow := c.slow
	c.mu.Unlock()
	if slow != nil {
		<-slow
	}
}

func (c *convCtl) Conversations() (out []core.ConversationInfo, err error) {
	c.wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, v := range c.list {
		out = append(out, core.ConversationInfo{ID: v.ID, Title: v.Title, Started: v.Started, Updated: v.Updated, Turns: 1})
	}
	return out, nil
}

func (c *convCtl) LoadConversation(id string) (core.Conversation, error) {
	c.wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, v := range c.list {
		if v.ID == id {
			v.Messages = slices.Clone(v.Messages)
			return v, nil
		}
	}
	return core.Conversation{}, errors.New("no such conversation")
}

func (c *convCtl) DeleteConversation(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "delete "+id)
	c.list = slices.DeleteFunc(c.list, func(v core.Conversation) bool { return v.ID == id })
	return nil
}

func (c *convCtl) NewConversation() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "new")
}

func (c *convCtl) asked() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.calls, ", ")
}

// say adds a message to the current conversation and returns the event of it.
func (c *convCtl) say(role core.Role, text string) core.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list[0].Messages = append(slices.Clone(c.list[0].Messages), core.Message{Role: role, Text: text, At: convNow})
	return core.Event{Kind: core.EvAssistantMessage, Conversation: c.list[0].ID}
}

// fakeConvs is a window whose text is 7 wide a letter and 16 high a line.
type fakeConvs struct {
	t       *testing.T
	parts   conversations.Sheet
	at      convRects
	rows    []conversations.Entry
	sel     int
	fills   int
	places  int
	w, h    int
	focus_  convPart
	focuses []convPart
	text    string
	writes  int
	end     bool
}

func (r *fakeConvs) set(c convPart, s conversations.PartState) { r.parts.Parts[c] = s }
func (r *fakeConvs) fill(rows []conversations.Entry, selected int) {
	if rows != nil {
		r.rows = slices.Clone(rows)
		r.fills++
	}
	r.sel = selected
}
func (r *fakeConvs) place(at convRects, _ conversations.Sheet) { r.at = at; r.places++ }
func (r *fakeConvs) size() (int, int)                          { return r.w, r.h }
func (r *fakeConvs) focused() convPart                         { return r.focus_ }
func (r *fakeConvs) focus(c convPart) {
	if r.parts.Parts[c].Hidden || r.parts.Parts[c].Off {
		r.t.Errorf("the focus went to part %d, which can't have it", c)
	}
	r.focus_ = c
	r.focuses = append(r.focuses, c)
}

func (r *fakeConvs) metrics() convMetrics {
	return convMetrics{sc: scale{dpi: baseDPI}, line: 16, size: func(_ convPart, s string, width int) (int, int) {
		w, h := 0, 0
		for l := range strings.SplitSeq(s, "\n") {
			n := 7 * len([]rune(l))
			w = max(w, n)
			if h += 16; width > 0 && n > width {
				h += 16 * ((n - 1) / width)
			}
		}
		return w, h
	}}
}

// Replace works in bytes: the texts here are ASCII but for marks, which cut nothing.
func (r *fakeConvs) Replace(at, n int, paras []conversations.Para) int {
	in := ""
	for _, p := range paras {
		for _, run := range p.Runs {
			in += strings.Map(func(c rune) rune {
				if c > 0x7E {
					return '?'
				}
				return c
			}, run.Text)
		}
		in += "\n"
	}
	r.text = r.text[:at] + in + r.text[at+n:]
	r.writes++
	return len(in)
}
func (r *fakeConvs) Caret() int  { return 0 }
func (r *fakeConvs) AtEnd() bool { return r.end }
func (r *fakeConvs) ToEnd()      {}
func (r *fakeConvs) ToTop()      {}

type convRig struct {
	t     *testing.T
	f     *convForm
	r     *fakeConvs
	ctl   *convCtl
	posts chan func()
	shut  bool // a guard holds
	turn  bool
}

func newConvRig(t *testing.T, w int) *convRig {
	g := &convRig{t: t, r: &fakeConvs{t: t, w: w, h: convHeight, sel: -1, focus_: -1}, ctl: newConvCtl(), posts: make(chan func(), 256)}
	pane := conversations.NewPane(g.ctl, func(fn func()) bool { g.posts <- fn; return true }, func() {
		if g.f != nil {
			g.f.sync()
		}
	})
	g.f = newConvForm(pane, g.r, pluginAccess{open: func() bool { return !g.shut }, busy: func() bool { return g.turn }})
	g.f.sync()
	pane.Open()
	t.Cleanup(pane.Close)
	g.until("the page", func() bool {
		return len(g.r.rows) == 3 && g.r.rows[2].Meta == "Finished c2" && strings.Contains(g.r.text, "c0")
	})
	return g
}

func (g *convRig) until(what string, ok func() bool) {
	g.t.Helper()
	deadline := time.After(5 * time.Second)
	for !ok() {
		select {
		case fn := <-g.posts:
			fn()
		case <-deadline:
			g.t.Fatalf("never happened: %s", what)
		}
	}
}

func (g *convRig) shows(c convPart) bool { return !g.r.parts.Parts[c].Hidden }

func TestConvsLayout(t *testing.T) {
	m := (&fakeConvs{}).metrics()
	var full conversations.Sheet
	for c := range full.Parts {
		full.Parts[c].Text = "Some words"
		if convSpecs[c].kind != convButton {
			full.Parts[c].Text = strings.Repeat("some words ", 1+c%4)
		}
	}
	full.Parts[conversations.PartTitle].Text = strings.Repeat("a long title ", 40)
	full.Parts[conversations.PartQuestion].Text = strings.Repeat("a long question ", 60)
	full.Parts[conversations.PartNotice].Text = strings.Repeat("a long notice ", 200)
	for _, size := range [][2]int{{convWidth, convHeight}, {convMinWidth, 640}, {1600, 1000}} {
		p := full
		hide := []convPart{conversations.PartListStatus, conversations.PartListWhy, conversations.PartListRetry,
			conversations.PartStatus, conversations.PartWhy, conversations.PartRetry, conversations.PartDelete}
		if conversations.Split(size[0]) == 0 {
			hide = append(hide, conversations.PartList)
		}
		for _, c := range hide {
			p.Parts[c].Hidden = true
		}
		at, cut := layoutConvs(p, size[0], size[1], m)
		for a := range at {
			if (at[a] == pxRect{}) != p.Parts[a].Hidden {
				t.Errorf("%v: part %d at %v, hidden %t", size, a, at[a], p.Parts[a].Hidden)
				continue
			}
			if r := at[a]; !p.Parts[a].Hidden && (r.x0 < 0 || r.y0 < 0 || r.x1 > size[0] || r.y1 > size[1] || r.w() <= 0 || r.h() <= 0) {
				t.Errorf("%v: part %d is out of the window: %v", size, a, r)
			}
			for b := range a {
				if r, q := at[a], at[b]; !p.Parts[a].Hidden && !p.Parts[b].Hidden && r.x0 < q.x1 && q.x0 < r.x1 && r.y0 < q.y1 && q.y0 < r.y1 {
					t.Errorf("%v: parts %d %v and %d %v overlap", size, a, r, b, q)
				}
			}
		}
		if h := at[conversations.PartTranscript].h(); h < 100 {
			t.Errorf("%v: the transcript is %d high", size, h)
		}
		if !strings.HasSuffix(cut[conversations.PartTitle], "…") || !strings.HasSuffix(cut[conversations.PartQuestion], "…") {
			t.Errorf("%v: long titles aren't cut: %v", size, cut)
		}
	}
}

func TestConvsLiveUpdatesTouchOnlyWhatChanged(t *testing.T) {
	g := newConvRig(t, convWidth)
	g.r.focus_ = conversations.PartTranscript
	fills, places, writes, text := g.r.fills, g.r.places, g.r.writes, g.r.text
	for range 5 {
		g.f.sync()
	}
	if g.r.fills != fills || g.r.places != places || g.r.writes != writes {
		t.Error("the same page was written again")
	}
	g.f.pane.Apply(g.ctl.say(core.RoleAssistant, "One more thing"))
	g.until("the reply", func() bool { return strings.Contains(g.r.text, "One more thing") })
	if !strings.HasPrefix(g.r.text, text) || g.r.writes != writes+1 {
		t.Error("what was there was written again")
	}
	if g.r.places != places || len(g.r.focuses) != 0 {
		t.Errorf("an update moved controls %d times, the focus to %v", g.r.places-places, g.r.focuses)
	}
}

func TestConvsNeverWaitForTheHistory(t *testing.T) {
	g := newConvRig(t, convWidth)
	g.ctl.mu.Lock()
	g.ctl.slow = make(chan struct{})
	g.ctl.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.f.pick(1, true)
		g.f.click(conversations.PartNew, false, true)
		g.f.click(conversations.PartDelete, false, true)
		g.f.click(conversations.PartConfirm, false, true)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the UI thread waits for the history")
	}
	if g.r.sel != 1 || !g.shows(conversations.PartStatus) {
		t.Error("the row pressed isn't selected at once")
	}
	close(g.ctl.slow)
	g.until("the deletion", func() bool { return len(g.r.rows) == 2 })
}

func TestConvsAccess(t *testing.T) {
	g := newConvRig(t, convWidth)
	// Under a guard nothing counts, whoever does it, and the list shows the truth again.
	g.shut = true
	g.r.sel = 2
	g.f.pick(2, true)
	g.f.click(conversations.PartNew, false, true)
	g.f.remove(true)
	if g.f.escape() || g.r.sel != 0 || g.shows(conversations.PartQuestion) || g.ctl.asked() != "" {
		t.Errorf("under a guard: selected %d, asked for %q", g.r.sel, g.ctl.asked())
	}
	g.shut = false
	// Without a click or key behind it, only while the agent can't act.
	g.turn = true
	g.f.pick(2, false)
	g.f.click(conversations.PartNew, false, false)
	if g.r.sel != 0 || g.ctl.asked() != "" {
		t.Errorf("during a turn: selected %d, asked for %q", g.r.sel, g.ctl.asked())
	}
	g.f.pick(2, true)
	g.f.remove(true)
	if g.r.sel != 2 || g.r.focus_ != conversations.PartCancel {
		t.Errorf("the user's own keys: selected %d, focus on %d", g.r.sel, g.r.focus_)
	}
	g.f.click(conversations.PartConfirm, false, false)
	if g.ctl.asked() != "" {
		t.Error("deleted during a turn with nobody's click")
	}
	g.f.click(conversations.PartConfirm, false, true)
	g.until("the deletion", func() bool { return len(g.r.rows) == 2 })
	// The row is gone, and pressing what is hidden does nothing.
	g.f.click(conversations.PartConfirm, false, true)
	if g.ctl.asked() != "delete c2" {
		t.Errorf("asked for %q", g.ctl.asked())
	}
}

func TestConvsNarrowWindow(t *testing.T) {
	g := newConvRig(t, convMinWidth)
	if !g.shows(conversations.PartList) || g.shows(conversations.PartTranscript) {
		t.Fatal("it doesn't start with the list alone")
	}
	g.f.pick(1, true)
	g.f.open(true)
	if g.shows(conversations.PartList) || !g.shows(conversations.PartBack) || g.r.focus_ != conversations.PartBack {
		t.Error("the conversation doesn't come forward")
	}
	// Wider, both show; the focus isn't left on a control that went away.
	g.r.w = convWidth
	g.f.sync()
	if !g.shows(conversations.PartList) || !g.shows(conversations.PartTitle) || g.shows(conversations.PartBack) || g.r.focus_ != conversations.PartList {
		t.Errorf("wide again: focus on %d", g.r.focus_)
	}
	g.r.w = convMinWidth
	g.f.sync()
	if !g.f.escape() || !g.shows(conversations.PartList) || g.f.escape() {
		t.Error("Esc isn't Back")
	}
}
