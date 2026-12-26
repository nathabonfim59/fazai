package setup

import (
	"context"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// GroupAdder adds the user to the input group; see internal/inputgroup, which the host adapts.
type GroupAdder interface {
	// Standing reads whether the user needs adding, or a new login.
	Standing() Standing
	// Command is exactly what Add will run, or "" when it can't.
	Command() string
	// Add runs it and waits for the password. It blocks. Its words are for the user, "" on success.
	Add(ctx context.Context) copybook.Key
}

// Standing is where the user stands with the input group.
type Standing int

const (
	StandingFine    Standing = iota // nothing to offer
	StandingOutside                 // can be added
	StandingLogin                   // added: a new login is needed
)

// afterTurn is how long after a turn the button still refuses: input the agent sent may arrive
// a moment after the turn that sent it.
const afterTurn = time.Second

// groupOffer decides what the page shows of the input group and who may start it. GTK-free; the
// page confines it to its thread.
type groupOffer struct {
	adder    GroupAdder // nil for no offer
	standing Standing
	command  string
	adding   bool
	failure  copybook.Key

	state core.State
	freed time.Time // when the last turn ended
	now   func() time.Time
}

// groupView is what the page shows. The zero value shows nothing.
type groupView struct {
	shown   bool
	login   bool // added: only a new login is missing
	command string
	button  string
	can     bool
	note    string
}

func newGroupOffer(a GroupAdder, s core.State) *groupOffer {
	return &groupOffer{adder: a, state: s, now: time.Now}
}

// read looks at the system again. broken is whether takeover detection fails now.
func (g *groupOffer) read(broken bool) {
	if g.adder == nil || g.adding {
		return
	}
	g.standing, g.command = StandingFine, ""
	if !broken {
		return
	}
	g.standing = g.adder.Standing()
	if g.standing == StandingOutside {
		if g.command = g.adder.Command(); g.command == "" {
			g.standing = StandingFine // the check's own text says what to type
		}
	}
}

// turn follows the controller's state.
func (g *groupOffer) turn(s core.State) {
	if g.state.Busy() && !s.Busy() {
		g.freed = g.now()
	}
	g.state = s
}

// free reports that no turn runs, nor just did. The agent acts only in a turn, so a press now is
// the user's own.
func (g *groupOffer) free() bool {
	return !g.state.Busy() && g.now().Sub(g.freed) >= afterTurn
}

// begin takes a press; false refuses it.
func (g *groupOffer) begin(now core.State) bool {
	g.turn(now)
	if g.adder == nil || g.adding || g.standing != StandingOutside || !g.free() {
		return false
	}
	g.adding, g.failure = true, ""
	return true
}

func (g *groupOffer) ended(failure copybook.Key) { g.adding, g.failure = false, failure }

func (g *groupOffer) view() groupView {
	switch g.standing {
	case StandingLogin:
		return groupView{shown: true, login: true, note: copybook.Text(copybook.SetupGroupLogin)}
	case StandingOutside:
		v := groupView{shown: true, command: g.command, button: copybook.Text(copybook.SetupGroupAdd), can: !g.adding && !g.state.Busy()}
		switch {
		case g.adding:
			v.button = copybook.Text(copybook.SetupGroupAdding)
		case g.state.Busy():
			v.note = copybook.Text(copybook.SetupGroupBusy)
		case g.failure != "":
			v.note = copybook.Text(g.failure)
		}
		return v
	}
	return groupView{}
}
