package conversations

import (
	"strings"
	"time"
	"unicode/utf16"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	hudtext "github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The transcript of a window of native controls: one long text the user can select and copy from,
// in the system's own text view. What is there already is never written again when a conversation
// grows, so the user keeps their place and their selection.

// Ink is how a run of the transcript is written.
type Ink uint8

const (
	InkBody Ink = iota
	InkMeta     // who and when: muted
	InkStep     // what a step did: bold
	InkMono     // the command or the text of a step
	InkBad
	InkWarn
	InkLink // does something when pressed
	InkCount
)

// Run is a stretch of text in one ink, without a line break.
type Run struct {
	Text string
	Ink  Ink
}

// Para is a paragraph. In a Doc a line break ends each one, the last one too.
type Para struct {
	Runs  []Run
	Above int  // logical pixels over it
	In    bool // it belongs to the step above it
}

// Doc is the native text. Places in it count UTF-16 units, as both systems do, and a line break is
// one.
type Doc interface {
	// Replace puts paras in place of the n units from at on, and returns how many units they
	// take. It moves neither what is in view nor the selection.
	Replace(at, n int, paras []Para) int
	// AtEnd reports whether the end is in view.
	AtEnd() bool
	ToEnd()
	ToTop()
	// Caret is where the user is in the text: the start of the selection.
	Caret() int
}

const (
	// batchRunes is about how much text goes into a Doc at a time: a long conversation comes in
	// pieces, with the window alive in between.
	batchRunes = 48 << 10

	markDone, markFailed, markDenied, markCut = "✓", "×", "–", "…"
)

// Transcript is what a Doc shows of a conversation.
type Transcript struct {
	later   func(func()) // runs a function on the UI thread, not now
	changed func()

	id     string
	shown  []core.Message // the messages in the doc; a prefix of want
	want   []core.Message
	sizes  []int // of each of them in the doc
	total  int
	open   map[int]bool // steps shown in full, by message
	redo   map[int]bool // steps to write again
	all    bool         // new ones are opened too
	longs  int          // steps among shown that have more to show
	follow bool         // the end was in view when a complete transcript grew
	partly bool         // the rest is still to come
	queued bool         // and a turn of the UI thread for it is asked for
	stale  int          // so many of the messages shown, from the first on, have another look's colours
	fixing bool         // and a turn of the UI thread for them is asked for
}

func newTranscript(later func(func()), changed func()) *Transcript {
	return &Transcript{later: later, changed: changed, open: map[int]bool{}, redo: map[int]bool{}}
}

// long reports whether a step has more to show than it does at first, and whether all of them do.
func (t *Transcript) long() (any, open bool) {
	return t.longs > 0, t.longs > 0 && len(t.open) >= t.longs
}

func hasMore(m core.Message) bool { return m.Role == core.RoleStep && stepLabels(m.Step).long }

// openAll shows every step in full, or none.
func (t *Transcript) openAll(on bool) {
	t.all = on
	for i, m := range t.shown {
		if hasMore(m) && t.open[i] != on {
			t.flip(i)
		}
	}
}

func (t *Transcript) flip(i int) {
	if t.open[i] {
		delete(t.open, i)
	} else {
		t.open[i] = true
	}
	t.redo[i] = true
}

// stepAt is the step at a place of the doc that has more to show, by message, or -1.
// The end of the text, where Ctrl+End puts the caret, still belongs to the last message.
func (t *Transcript) stepAt(at int) int {
	if at < 0 {
		return -1
	}
	for i, n := range t.sizes {
		if at < n || at == n && i == len(t.sizes)-1 {
			if !hasMore(t.shown[i]) {
				return -1
			}
			return i
		}
		at -= n
	}
	return -1
}

// toggle opens or closes the step at a place of the doc.
func (t *Transcript) toggle(at int) bool {
	i := t.stepAt(at)
	if i >= 0 {
		t.flip(i)
	}
	return i >= 0
}

// link reports whether a place of the doc is on a run that does something when pressed.
func (t *Transcript) link(at int, now time.Time) bool {
	if at < 0 {
		return false
	}
	for i, size := range t.sizes {
		if at >= size {
			at -= size
			continue
		}
		if !hasMore(t.shown[i]) {
			return false
		}
		for _, p := range t.paras(i, now) {
			for _, r := range p.Runs {
				n := Para{Runs: []Run{r}}.units() - 1
				if at < n {
					return r.Ink == InkLink
				}
				at -= n
			}
			if at == 0 {
				return false // the line's end
			}
			at--
		}
	}
	return false
}

// show brings doc to msgs of the conversation id. Another conversation starts at its top.
func (t *Transcript) show(doc Doc, id string, msgs []core.Message, now time.Time) {
	fresh := id != t.id
	if fresh {
		t.id, t.all, t.follow = id, false, false
	}
	keep := 0
	if !fresh {
		keep = t.same(msgs)
	}
	if keep < len(t.shown) {
		t.cut(doc, keep)
	}
	if fresh {
		doc.ToTop()
	}
	t.want = msgs
	for i := range t.redo {
		if i < len(t.shown) {
			at := 0
			for _, n := range t.sizes[:i] {
				at += n
			}
			n := doc.Replace(at, t.sizes[i], t.paras(i, now))
			t.total += n - t.sizes[i]
			t.sizes[i] = n
		}
	}
	clear(t.redo)
	if t.stale > 0 && !t.fixing {
		t.fix(doc, now)
	}
	if !t.queued {
		// While a long one is still coming in, its end so far is no place to follow.
		if n := len(t.shown); n > 0 && n < len(t.want) && !t.partly {
			t.follow = doc.AtEnd()
		}
		t.more(doc, now)
	}
}

// same is how many of the messages shown are also the first of msgs.
func (t *Transcript) same(msgs []core.Message) int {
	if sameSnapshot(t.want, msgs) {
		return len(t.shown)
	}
	n := 0
	for n < len(t.shown) && n < len(msgs) && sameMessage(t.shown[n], msgs[n]) {
		n++
	}
	return n
}

// cut takes everything from message keep on out of the doc.
func (t *Transcript) cut(doc Doc, keep int) {
	at := 0
	for _, n := range t.sizes[:keep] {
		at += n
	}
	doc.Replace(at, t.total-at, nil)
	for i := keep; i < len(t.shown); i++ {
		if hasMore(t.shown[i]) {
			t.longs--
		}
		delete(t.open, i)
		delete(t.redo, i)
	}
	t.stale = min(t.stale, keep)
	t.shown, t.sizes, t.total = t.shown[:keep:keep], t.sizes[:keep], at
}

// fix writes the last of the messages in another look's colours again, and has the rest follow in
// other turns of the UI thread. The words stay the same, so the user's place and selection do too.
func (t *Transcript) fix(doc Doc, now time.Time) {
	from, units := t.stale, 0
	for from > 0 && units < batchRunes {
		from--
		units += t.sizes[from]
	}
	at, n := 0, 0
	for i, size := range t.sizes[:t.stale] {
		if i < from {
			at += size
		} else {
			n += size
		}
	}
	var paras []Para
	for i := from; i < t.stale; i++ {
		size := 0
		for _, p := range t.paras(i, now) {
			paras = append(paras, p)
			size += p.units()
		}
		t.sizes[i] = size
	}
	wrote := doc.Replace(at, n, paras)
	sum := 0
	for _, size := range t.sizes[from:t.stale] {
		sum += size
	}
	t.sizes[t.stale-1] += wrote - sum
	t.total += wrote - n
	t.stale = from
	if from > 0 {
		t.fixing = true
		t.later(func() { t.fixing = false; t.changed() })
	}
}

// more writes the next messages, and has the rest follow in another turn of the UI thread.
func (t *Transcript) more(doc Doc, now time.Time) {
	from, runes := len(t.shown), 0
	var paras []Para
	var ends []int // in paras, after each message
	for i := from; i < len(t.want) && runes < batchRunes; i++ {
		m := t.want[i]
		if hasMore(m) {
			t.longs++
			if t.all {
				t.open[i] = true
			}
		}
		t.shown = t.want[:i+1]
		paras = append(paras, t.paras(i, now)...)
		ends = append(ends, len(paras))
		runes += len(m.Text)
		if m.Step != nil {
			runes += len(m.Step.Title) + len(m.Step.Detail) + len(m.Step.Error)
		}
	}
	t.partly = len(t.shown) < len(t.want)
	if len(ends) == 0 {
		return
	}
	was, sum, start := t.total, 0, 0
	for _, end := range ends {
		n := 0
		for _, p := range paras[start:end] {
			n += p.units()
		}
		t.sizes = append(t.sizes, n)
		sum, start = sum+n, end
	}
	if wrote := doc.Replace(was, 0, paras); wrote != sum {
		// The system counts some character differently; the last message takes the difference.
		t.sizes[len(t.sizes)-1] += wrote - sum
		sum = wrote
	}
	t.total += sum
	if t.partly {
		t.queued = true
		t.later(func() { t.queued = false; t.changed() })
		return
	}
	if t.follow {
		doc.ToEnd()
	}
	t.follow = false
}

func (p Para) units() int {
	n := 1
	for _, r := range p.Runs {
		for _, c := range r.Text {
			n += utf16.RuneLen(c)
		}
	}
	return n
}

// lines are the paragraphs of a text of several lines.
func lines(out []Para, text string, ink Ink, above int, in bool) []Para {
	for l := range strings.SplitSeq(text, "\n") {
		out = append(out, Para{Runs: []Run{{l, ink}}, Above: above, In: in})
		above = 0
	}
	return out
}

// paras writes message i as the page on Linux shows it.
func (t *Transcript) paras(i int, now time.Time) []Para {
	m := t.shown[i]
	if m.Role == core.RoleStep {
		return t.step(i, m, now)
	}
	who, above := copybook.ConversationsAssistant, style.Space12
	if m.Role == core.RoleUser {
		who, above = copybook.ConversationsYou, style.SectionGap
	}
	if i == 0 {
		above = 0
	}
	head := copybook.ConversationsJoin(copybook.Text(who), copybook.ConversationsWhen(m.At, now))
	return lines([]Para{{Runs: []Run{{head, InkMeta}}, Above: above}}, visibleText(m.Text), InkBody, style.Space4, false)
}

func (t *Transcript) step(i int, m core.Message, now time.Time) []Para {
	s := stepLabels(m.Step)
	mark, ink, when := markCut, InkMeta, m.At
	if m.Step != nil {
		switch m.Step.Status {
		case core.StepOK:
			mark = markDone
		case core.StepFailed:
			mark, ink = markFailed, InkBad
		case core.StepDenied:
			mark, ink = markDenied, InkWarn
		}
		if !m.Step.End.IsZero() {
			when = m.Step.End
		}
	}
	above := style.Space8
	if i == 0 {
		above = 0
	}
	// How it ended and when are in a tooltip on Linux, which a text doesn't have.
	end := copybook.ConversationsJoin(s.outcome, copybook.ConversationsWhen(when, now))
	out := []Para{{Above: above, Runs: []Run{{mark + " ", ink}, {oneLine(s.title), InkStep}, {"   " + end, InkMeta}}}}
	if s.note == "" {
		return out
	}
	ink, note := InkMono, hudtext.VisibleCommand(strings.ReplaceAll(s.note, "\r\n", "\n"))
	if s.failed {
		ink = InkMeta
	}
	if s.long && !t.open[i] {
		note = shortNote(note)
	}
	out = lines(out, note, ink, style.Space2, true)
	if s.long {
		k := copybook.ConversationsShowMore
		if t.open[i] {
			k = copybook.ConversationsShowLess
		}
		out = append(out, Para{In: true, Runs: []Run{{copybook.Text(k), InkLink}}})
	}
	return out
}

// shortNote is as much of a long note as fits in noteLines.
func shortNote(s string) string {
	n, breaks := 0, 0
	for i, r := range s {
		if r == '\n' {
			breaks++
		}
		if breaks == noteLines || n == noteLongRunes {
			return strings.TrimRight(s[:i], " \n") + "…"
		}
		n++
	}
	return s
}
