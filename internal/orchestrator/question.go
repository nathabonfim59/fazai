package orchestrator

import (
	"context"
	"errors"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// AskChange puts a change to fazai itself to the user as a turn of its own, without an agent, for
// what was found while no request ran. It returns false when something runs; done otherwise gets
// how it ended: nil after a yes, or an error such as tools.ErrNotAgreed or tools.ErrNoAnswer. done
// must not block.
func (c *Controller) AskChange(ch tools.Change, done func(error)) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.state.Busy() {
		return false
	}
	tr := c.beginTurnLocked(phaseAgent)
	tr.request, tr.ask, tr.hist = ch.Title, ch.Title, len(c.conv.Messages)
	if c.conv.Title == "" {
		c.conv.Title = shorten(ch.Title, titleRunes)
	}
	c.setStateLocked(core.StateThinking, "")
	c.startLocalLocked(tr, LocalAction{Title: ch.Title, Run: func(ctx context.Context) (LocalResult, error) {
		err := tools.Ask(ctx, ch)
		if err != nil && ctx.Err() != nil {
			err = tools.ErrNoAnswer // canceled: neither a yes nor a no
		}
		done(err)
		if errors.Is(err, tools.ErrNotAgreed) || errors.Is(err, tools.ErrNoAnswer) {
			return LocalResult{Say: "Nothing was changed."}, nil
		}
		return LocalResult{}, err
	}})
	return true
}
