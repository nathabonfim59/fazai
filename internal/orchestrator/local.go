package orchestrator

import (
	"context"
	"fmt"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// maxLocalError bounds the text of a failed local action, in characters.
const maxLocalError = 300

// startLocalLocked runs a plugin's action for the current turn. No agent process is started,
// replaced or told: a warm one hears about it with its next message (missedLocked) and a new one
// from the conversation's text.
//
// The action is a call without a session or a step of its own, so the tools it uses are nested
// calls and get the usual approval, takeover and step handling. Events keep the shape of an agent
// turn: user_message, state thinking, its steps, assistant_message (when Say isn't blank),
// turn_done, state done. Without a reply the HUD shows the finished turn for its shortest time and
// hides by itself.
//
// Grounding is dropped before the action, so it can't click by a screenshot the agent took
// earlier, and after it when it ran steps, so the agent can't click by one the action took.
func (c *Controller) startLocalLocked(tr *turn, act LocalAction) {
	root := newCall(tr.ctx, "local", tr, nil)
	tr.local = root
	c.deps.Tools.Reset()
	c.spawnLocked(func() { c.runLocal(tr, root, act) })
}

func (c *Controller) runLocal(tr *turn, root *call, act LocalAction) {
	res, err := runAction(tools.WithInvoker(root.ctx, c.invoker(root)), act)
	c.closeInvoker(root)
	c.mu.Lock()
	defer c.mu.Unlock()
	root.cancel(errCallDone)
	close(root.done)
	if !c.currentLocked(tr) {
		return // cancelled or taken over meanwhile
	}
	if err != nil {
		msg := shorten(err.Error(), maxLocalError)
		if msg == "" {
			msg = actionName(act) + " failed"
		}
		c.failLocked(tr, msg)
		return
	}
	if tr.steps > 0 {
		c.deps.Tools.Reset()
	}
	if ask := strings.TrimSpace(res.Ask); ask != "" {
		// The same turn goes on with the agent. What the user said and what the action did
		// precede its message, as history for a new process and as missed for a warm one.
		c.missedLocked(tr, "fazai then passed it on to you as the message below.")
		tr.local, tr.localActs, tr.localSteps = nil, false, tr.steps
		tr.ask = ask
		c.startSubLocked(tr, ask, len(c.conv.Messages))
		return
	}
	c.assistantTextLocked(tr, "", strings.TrimSpace(res.Say))
	c.doneLocked(tr)
}

// runAction runs act; a panic in it fails the turn, not the daemon.
func runAction(ctx context.Context, act LocalAction) (res LocalResult, err error) {
	defer func() {
		if recover() != nil {
			res, err = LocalResult{}, fmt.Errorf("%s stopped unexpectedly", actionName(act))
		}
	}()
	return act.Run(ctx)
}

func actionName(act LocalAction) string {
	if act.Title == "" {
		return "The plugin"
	}
	return act.Title
}

// stopLocalLocked cancels the running local turn because the user took over. Idle hides the HUD,
// so a notice says why it stopped.
func (c *Controller) stopLocalLocked(reason string) {
	c.cancelLocked(reason)
	c.noticeLocked(reason + ", so fazai stopped")
}

// missedLocked keeps what a local turn did for a warm agent process, which took no part in it;
// outcome is how it ended when no reply says so. Agent turns have nothing to note, and without a
// process the next one gets the conversation itself.
func (c *Controller) missedLocked(tr *turn, outcome string) {
	s := c.sess
	if tr.local == nil || s == nil || tr.hist > len(c.conv.Messages) {
		return
	}
	for _, m := range c.conv.Messages[tr.hist:] {
		switch m.Role {
		case core.RoleUser:
			s.missed = append(s.missed, "User: "+shorten(m.Text, maxMissedRunes))
		case core.RoleAssistant:
			s.missed = append(s.missed, "fazai: "+shorten(m.Text, maxMissedRunes))
		case core.RoleStep:
			if m.Step != nil {
				s.missed = append(s.missed, "Action taken: "+shorten(stepSummary(m.Step), maxMissedRunes))
			}
		}
	}
	if outcome != "" {
		s.missed = append(s.missed, shorten(outcome, maxMissedRunes))
	}
	if n := len(s.missed) - maxMissedLines; n > 0 {
		s.missed = append([]string(nil), s.missed[n:]...)
	}
}
