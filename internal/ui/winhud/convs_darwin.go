package winhud

import (
	"log/slog"
	"strings"
	"unicode/utf16"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// macConvs is the conversations window, on the main thread. The page is convForm's; this is its
// convOps on a cocoa.Form, under the rules of macSettings and macPlugins.
type macConvs struct {
	h   *HUD
	ctl core.Controller

	pane *conversations.Pane
	form *convForm
	f    storyOps
	ref  *surfaceRef
	win  *macWindow
	up   bool // the user wants it on screen; a guard may hide it meanwhile
	been bool // shown before, so it stays where the user left it

	at    convRects
	text  [conversations.PartCount]string // what each was last given
	name  [conversations.PartCount]string
	hint  [conversations.PartCount]string
	given [conversations.PartCount]bool
	// What a click or key meant is gone once these moved.
	fills, writes uint64
	moved         bool // the selection did, and a pass for it is asked for
}

// storyOps is a formOps with the controls of a transcript.
type storyOps interface {
	formOps
	WriteStory(id, at, n int, text string, runs []cocoa.StoryRun) error
	StoryCaret(id int) int
	StoryAtEnd(id int) bool
	ScrollStory(id int, end bool)
}

var _ convOps = (*macConvs)(nil)

func newMacConvs(h *HUD, ctl core.Controller) *macConvs { return &macConvs{h: h, ctl: ctl} }

// present shows the window, or brings it forward.
func (m *macConvs) present() {
	if err := m.make(); err != nil {
		slog.Warn("winhud: open the conversations window", "err", err)
		return
	}
	m.pane.Open()
	m.up = true
	if err := m.win.bringUp(m.ref); err != nil {
		slog.Warn("winhud: show the conversations window", "err", err)
	}
}

// follow takes a controller event.
func (m *macConvs) follow(ev core.Event) {
	if m.pane != nil {
		m.pane.Apply(ev)
	}
}

// A control's id is its part's, from 1 on.
func convID(c convPart) int { return int(c) + 1 }

// make builds the window, hidden and under the guards, the first time.
func (m *macConvs) make() error {
	if m.f != nil {
		return nil
	}
	f, err := m.h.host.newForm(copybook.Text(copybook.ConversationsWindowTitle), convWidth, convHeight, convMinWidth, convMinHeight, cocoa.FormEvents{
		Allow: func(in cocoa.Input) bool { return m.up && !in.Secondary && m.h.fromUser(in.At, in.Own) },
		Click: func(id int, on bool, by cocoa.Action) {
			c := convPart(id - 1)
			m.act("use the conversations", c, by, func(real bool) {
				switch {
				case c != conversations.PartList:
					m.form.click(c, on, real)
				case on:
					m.form.open(real)
				default:
					m.form.remove(real)
				}
			})
		},
		// Pick is a row of the list, or a place in the transcript.
		Pick: func(id, n int, by cocoa.Action) {
			c := convPart(id - 1)
			m.act("read a conversation", c, by, func(real bool) {
				if c == conversations.PartList {
					m.form.pick(n, real)
				} else {
					m.form.link(n, real)
				}
			})
		},
		Edit: func(int, string, cocoa.Action) {},
		Left: func(int, cocoa.Action) {},
		Key: func(_ int, escape bool, by cocoa.Action) {
			if !escape {
				return
			}
			m.act("go back", -1, by, func(bool) {
				if !m.form.escape() {
					m.close()
				}
			})
		},
		Resized: func() {
			if m.form != nil {
				m.form.sync()
			}
		},
		Moved: func() {
			if m.moved {
				return
			}
			m.moved = true
			m.h.later("follow the selection", func() {
				m.moved = false
				if m.f != nil {
					m.pane.CaretMoved(m.Caret())
				}
			})
		},
		Close: func() { m.h.later("close the conversations window", m.close) },
		Keyed: func() {},
	})
	if err != nil {
		return err
	}
	story, ok := f.(storyOps)
	if !ok {
		f.Close()
		return cocoa.ErrUnavailable
	}
	if err := addConvControls(f); err != nil {
		f.Close()
		return err
	}
	win := &macWindow{
		name: "conversations window", shown: m.h.plat.shown, hide: f.Hide, isKey: f.Key,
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
	m.f, m.win, m.ref = story, win, ref
	m.h.wear(f)
	m.pane = conversations.NewPane(m.ctl, func(fn func()) bool { return m.h.q.post(fn) == nil }, func() {
		if m.form != nil {
			m.form.sync()
		}
	})
	m.form = newConvForm(m.pane, m, pluginAccess{open: m.h.ov.inputAllowed, busy: func() bool { return m.ctl.Status().State.Busy() }})
	m.form.sync()
	return nil
}

var macConvKinds = map[convKind]cocoa.ControlKind{
	convText: cocoa.ControlText, convTitle: cocoa.ControlHeading, convMessage: cocoa.ControlNote, convButton: cocoa.ControlButton,
	convCheck: cocoa.ControlCheck, convList: cocoa.ControlItems, convStory: cocoa.ControlStory,
}

func addConvControls(f formOps) error {
	var tab []int
	for i, s := range convSpecs {
		n := cocoa.Control{ID: convID(convPart(i)), Kind: macConvKinds[s.kind], Muted: s.tone == convMuted}
		if s.tone == convBad {
			n.Tone = cocoa.ToneBad
		}
		if err := f.Add(n); err != nil {
			return err
		}
		if s.kind != convText && s.kind != convTitle {
			tab = append(tab, n.ID)
		}
	}
	return f.Order(tab)
}

// act runs an action in the next pass, unless a guard came in between; see macPlugins.act. An
// action on what changed meanwhile isn't what the user meant.
func (m *macConvs) act(what string, c convPart, by cocoa.Action, fn func(real bool)) {
	if m.form == nil {
		return
	}
	stamp := func() uint64 {
		switch c {
		case -1:
			return 0
		case conversations.PartList:
			return m.fills
		case conversations.PartTranscript:
			return m.writes
		}
		return m.form.version
	}
	gen, was := m.h.ov.inputGeneration(), stamp()
	ok := m.up && !by.Own && (!by.Real || m.h.fromUser(by.At, by.Own))
	m.h.later(what, func() {
		if m.f == nil {
			return
		}
		if ok && m.up && m.h.ov.inputAllowed() && m.h.ov.inputGeneration() == gen && stamp() == was {
			fn(by.Real)
		} else if c >= 0 {
			m.form.refused(c)
		}
		m.form.sync()
	})
}

func (m *macConvs) close() {
	if !m.up {
		return
	}
	m.up = false
	m.pane.Hide()
	if err := m.ref.setIntended(false); err != nil {
		slog.Warn("winhud: close the conversations window", "err", err)
	}
}

// free ends it, before the overlay closes.
func (m *macConvs) free() {
	if m.f == nil {
		return
	}
	m.up = false
	m.pane.Close()
	if err := m.ref.unregister(); err != nil {
		slog.Debug("winhud: unregister the conversations window", "err", err)
	}
	m.h.unwear(m.f)
	m.f.Close()
	m.f, m.form, m.pane = nil, nil, nil
}

func (m *macConvs) warn(what string, err error) {
	if err != nil {
		slog.Warn("winhud: conversations window", "change", what, "err", err)
	}
}

func (m *macConvs) set(c convPart, s conversations.PartState) {
	if c == conversations.PartTranscript && s.Hint != "" {
		s.Hint = copybook.Text(copybook.ConversationsTranscriptHintMac)
	}
	fresh := !m.given[c] || m.text[c] != s.Text || m.name[c] != s.Name || m.hint[c] != s.Hint
	m.given[c], m.text[c], m.name[c], m.hint[c] = true, s.Text, s.Name, s.Hint
	named := convSpecs[c].kind == convList || convSpecs[c].kind == convStory
	m.warn("set a control", m.f.Set(convID(c), cocoa.ControlState{
		Text: s.Text, SetText: fresh && !named, Hidden: s.Hidden, Disabled: s.Off, On: s.On,
	}))
	if named && fresh {
		s.Name = s.Text
	}
	if fresh && s.Name != "" {
		m.warn("name a control", m.f.Describe(convID(c), s.Name, s.Hint))
	}
}

func (m *macConvs) fill(rows []conversations.Entry, selected int) {
	var items []string
	if rows != nil {
		m.fills++
		items = make([]string, len(rows))
		for i, e := range rows {
			items[i] = cocoa.ItemRow(e.Title, e.When, e.Meta, e.Spoken(), e.Off)
		}
	}
	m.warn("fill the list", m.f.SetRows(convID(conversations.PartList), items, selected))
}

func (m *macConvs) place(at convRects, _ conversations.Sheet) {
	m.warn("lay out", m.f.SetBody(float64(convHeight), 0))
	for i, r := range at {
		if r == m.at[i] || r == (pxRect{}) {
			continue
		}
		m.at[i] = r
		m.warn("place a control", m.f.Place(convID(convPart(i)), cocoa.Rect{X: float64(r.x0), Y: float64(r.y0), W: float64(r.w()), H: float64(r.h())}))
	}
}

func (m *macConvs) metrics() convMetrics {
	line, _ := m.f.Metrics()
	return convMetrics{sc: formScale, line: int(line), size: func(c convPart, text string, width int) (int, int) {
		w, h := m.h.host.measure(macConvKinds[convSpecs[c].kind], text, float64(width))
		return int(w), int(h)
	}}
}

func (m *macConvs) size() (int, int) {
	w, h := m.f.Size()
	return int(w), int(h)
}

func (m *macConvs) focused() convPart { return convPart(m.f.Focused() - 1) }
func (m *macConvs) focus(c convPart)  { m.f.Focus(convID(c)) }

var macInks = [conversations.InkCount]cocoa.StoryInk{
	conversations.InkBody: cocoa.StoryBody, conversations.InkMeta: cocoa.StoryMuted, conversations.InkStep: cocoa.StoryBold,
	conversations.InkMono: cocoa.StoryMono, conversations.InkBad: cocoa.StoryBad, conversations.InkWarn: cocoa.StoryWarn,
	conversations.InkLink: cocoa.StoryLink,
}

func (m *macConvs) Replace(at, n int, paras []conversations.Para) int {
	var b strings.Builder
	var runs []cocoa.StoryRun
	units := 0
	for _, p := range paras {
		look := cocoa.StoryRun{Above: float64(p.Above)}
		if p.In {
			look.In = 20
		}
		for i, r := range p.Runs {
			text := r.Text
			if i == len(p.Runs)-1 {
				text += "\n"
			}
			look.At, look.Len, look.Ink = units, unitsOf(text), macInks[r.Ink]
			if look.Ink == cocoa.StoryLink && i == len(p.Runs)-1 {
				look.Len-- // the line's end is no link
				runs = append(runs, look)
				look.At, look.Len, look.Ink = look.At+look.Len, 1, cocoa.StoryBody
				units += runs[len(runs)-1].Len
			}
			runs = append(runs, look)
			units += look.Len
			b.WriteString(text)
		}
		if len(p.Runs) == 0 {
			look.At, look.Len = units, 1
			runs = append(runs, look)
			units++
			b.WriteByte('\n')
		}
	}
	m.writes++
	if err := m.f.WriteStory(convID(conversations.PartTranscript), at, n, b.String(), runs); err != nil {
		m.warn("write the transcript", err)
		return n // as it was
	}
	return units
}

func unitsOf(s string) (n int) {
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func (m *macConvs) AtEnd() bool { return m.f.StoryAtEnd(convID(conversations.PartTranscript)) }
func (m *macConvs) Caret() int  { return m.f.StoryCaret(convID(conversations.PartTranscript)) }
func (m *macConvs) ToEnd()      { m.f.ScrollStory(convID(conversations.PartTranscript), true) }
func (m *macConvs) ToTop()      { m.f.ScrollStory(convID(conversations.PartTranscript), false) }
