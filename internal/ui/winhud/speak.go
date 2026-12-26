package winhud

import (
	"slices"

	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
)

// Every window of the capsule has a name and a role for screen readers, and a question is
// announced with the keys that answer it. Only reading: no action is offered to them, since any
// program could use it as they do, while the keys count only when the user's own hand pressed them.

// spoken is what a screen reader has for one window.
type spoken struct {
	button bool
	text   string
}

// spokenSurface is a surface screen readers can read. A system that can't is no reason to stop
// the HUD, so failures stay with the surface.
type spokenSurface interface {
	// describe names the window.
	describe(spoken)
	// announce has readers speak the window's text now, whatever has the focus, and leaves the
	// focus alone.
	announce()
}

// told is what readers were last told of a question.
type told struct {
	q    shownText
	page int
	text string
}

// syncSpoken names the windows of a new frame, and announces a question once it is on screen, and
// every page of a long one. It runs after the shortcuts were taken, so it names the ones that work.
func (l *hudLoop) syncSpoken() {
	f := l.frame
	if f.Empty() {
		l.said, l.told = nil, told{}
		return
	}
	if !f.Scene.HasApproval {
		l.told = told{}
	}
	if f != l.said || l.pages.refused != l.saidRefused {
		l.said, l.saidRefused = f, l.pages.refused
		whole := l.wholeSpoken(f)
		// Readers take what is announced from the capsule's name, and take their time.
		if text := l.told.text; text != "" && l.told.q == textOf(f) {
			l.passive.describe(spoken{text: text})
		} else {
			l.passive.describe(spoken{text: whole})
		}
		for _, tg := range l.targets {
			if tg.inUse {
				tg.describe(l.spokenTarget(f, tg.t, whole))
			}
		}
	}
	l.announceQuestion(f)
}

func (l *hudLoop) announceQuestion(f *Frame) {
	if !f.Scene.HasApproval || !f.Scene.Approval.Enabled || !l.motion.pose.Settled() || !l.ov.onScreen(l.passive.ref) {
		return
	}
	q := textOf(f)
	if l.told.q == q && l.told.page == f.Page {
		return
	}
	if f.Page > 0 && l.pages.keys != nil && l.pages.tried != q.id {
		return // whether its keys work isn't known yet
	}
	last := !offers(f, ActionNext)
	if f.Page > 0 && last && f.Complete && !offers(f, ActionAllow) {
		return // Allow and its shortcut are about to come
	}
	text := l.wholeSpoken(f)
	if l.told.q == q {
		text = copybook.QuestionPage(f.Page, last, l.nextKeys()) + " " + l.answerSpoken(f)
	}
	l.told = told{q, f.Page, text}
	l.passive.describe(spoken{text: text})
	if s, ok := l.passive.ops.(spokenSurface); ok {
		s.announce()
	}
}

// wholeSpoken is all of the capsule. A question begins with how to turn its pages, if it has any,
// and ends with how to answer it.
func (l *hudLoop) wholeSpoken(f *Frame) string {
	text := layout.Spoken(f.Scene)
	if !f.Scene.HasApproval || !f.Scene.Approval.Enabled {
		return text
	}
	if f.Page > 0 {
		text = copybook.QuestionPages(l.nextKeys(), f.Complete) + "\n" + text
	}
	return text + "\n" + l.answerSpoken(f)
}

func offers(f *Frame, a Action) bool {
	return slices.ContainsFunc(f.Buttons, func(b Button) bool { return b.Target.Action == a })
}

// nextKeys is the shortcut for the next page, "" when it doesn't work.
func (l *hudLoop) nextKeys() string {
	if l.pages.keys == nil || l.pages.refused[pageKeyNext] {
		return ""
	}
	return shortcut.Must(pageBindings[pageKeyNext].chord).Label(l.answers.sys)
}

// answerSpelled is the shortcut k as readers should say it, "" when it doesn't work or its button
// isn't on f. A guard takes the shortcuts away for a moment, which changes nothing here.
func (l *hudLoop) answerSpelled(f *Frame, k answerKey) string {
	h := l.painter.hints
	if h.names[k] == "" || h.off[k] || !offers(f, answerBindings[k].action) {
		return ""
	}
	return answerBindings[k].chord.Label(l.answers.sys)
}

func (l *hudLoop) answerSpoken(f *Frame) string {
	return copybook.QuestionAnswer(l.answerSpelled(f, answerAllow), l.answerSpelled(f, answerDeny))
}

// spokenTarget is what t reads as on f, whose whole text is whole.
func (l *hudLoop) spokenTarget(f *Frame, t Target, whole string) spoken {
	switch t.Action {
	case ActionBody:
		return spoken{text: whole}
	case ActionReply:
		return spoken{text: f.Scene.Reply}
	case ActionExpand:
		key := copybook.HUDA11yExpandReply
		if f.Scene.Expanded {
			key = copybook.HUDA11yCollapseReply
		}
		return spoken{true, copybook.Text(key)}
	}
	for k, text := range [answerKeys]copybook.Key{answerDeny: copybook.HUDDeny, answerAllow: copybook.HUDAllow} {
		if t.Action == answerBindings[k].action {
			name := copybook.Text(text)
			if keys := l.answerSpelled(f, answerKey(k)); keys != "" {
				name += ", " + keys
			}
			return spoken{true, name}
		}
	}
	for _, b := range f.Buttons {
		if b.Target == t {
			return spoken{true, b.Label.S}
		}
	}
	return spoken{button: true}
}

// describe passes on what changed.
func (s *hudSurface) describe(d spoken) {
	if o, ok := s.ops.(spokenSurface); ok && d != s.spoken {
		s.spoken = d
		o.describe(d)
	}
}
