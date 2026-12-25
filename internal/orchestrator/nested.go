package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
)

const (
	// maxNesting is how many calls may be nested in one of the agent's (or in a local action).
	maxNesting = 4
	// maxNestedCalls bounds the nested calls of one turn: each one is a step in the history, and a
	// script's loop has no other limit.
	maxNestedCalls = 1000

	tooManyNestedText = "This request made too many tool calls, so fazai stopped making them."
)

// Errors of an Invoker that refuses a call outright; every other outcome is a tool result.
var (
	errInvokerOver = errors.New("the tool that wanted this already finished")
	errTooDeep     = fmt.Errorf("tools can't call each other more than %d levels deep", maxNesting)
)

// errOuterDone stops a nested call whose outer tool returned without waiting for it.
var errOuterDone = &stopCause{"The tool that started this action already finished, so it was stopped.", "Stopped: its tool finished first"}

// newCall returns a call whose context descends from parent. id is its key in turn.calls.
func newCall(parent context.Context, id string, tr *turn, s *session) *call {
	ctx, cancel := context.WithCancelCause(parent)
	return &call{id: id, tr: tr, sess: s, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		nest: make(chan struct{}, 1), over: make(chan struct{})}
}

func (cl *call) root() *call {
	for cl.parent != nil {
		cl = cl.parent
	}
	return cl
}

func (cl *call) isOver() bool {
	select {
	case <-cl.over:
		return true
	default:
		return false
	}
}

// invoker returns the Invoker for outer's tool. A nested call takes the same path as one of the
// agent's (execCall), except for the turn's gate: the outermost call already holds it, and nest
// lets one nested call run at a time at each level. So the running calls of a turn always form one
// chain, and only its last one touches the desktop.
//
// The nested call's context descends from the outer one's, so whatever stops the outer call stops
// it too. Once the user refused one, or the takeover watcher failed under one, every further call
// from the same outermost call gets that same answer: a script must not work around a "no".
func (c *Controller) invoker(outer *call) tools.Invoker {
	return func(ctx context.Context, name string, args json.RawMessage) (mcp.CallResult, error) {
		if outer.depth >= maxNesting {
			return mcp.CallResult{}, errTooDeep
		}
		select {
		case outer.nest <- struct{}{}:
			defer func() { <-outer.nest }()
		// Any of these makes admitNested refuse, which picks the right answer when several hold.
		case <-outer.over:
		case <-outer.ctx.Done():
		case <-ctx.Done():
		}
		cl, res, err := c.admitNested(ctx, outer)
		if cl == nil {
			return res, err
		}
		defer c.finishCall(cl)
		defer context.AfterFunc(ctx, func() {
			// ctx usually descends from outer's: keep the real reason when that was stopped.
			var sc *stopCause
			if !errors.As(context.Cause(ctx), &sc) {
				sc = errToolCancelled
			}
			cl.cancel(sc)
		})()
		res = c.execCall(cl, name, args)

		c.mu.Lock()
		defer c.mu.Unlock()
		if cl.stopped() {
			res = interrupted(cl)
		}
		if cl.refused || errors.Is(context.Cause(cl.ctx), errUnhealthy) {
			for p := outer; p != nil; p = p.parent {
				if p.halted == nil {
					p.halted = &res
				}
			}
		}
		return res, nil
	}
}

// admitNested checks that outer's tool may still make calls and records a new one.
func (c *Controller) admitNested(ctx context.Context, outer *call) (*call, mcp.CallResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tr := outer.tr
	switch {
	case outer.isOver():
		return nil, mcp.CallResult{}, errInvokerOver
	case outer.ctx.Err() != nil:
		return nil, interrupted(outer), nil
	case ctx.Err() != nil:
		return nil, errResult(errToolCancelled.text), nil
	case outer.halted != nil:
		return nil, *outer.halted, nil
	case tr.nested >= maxNestedCalls:
		return nil, errResult(tooManyNestedText), nil
	}
	tr.nested++
	// A slash is not valid in a request ID, so this can't be one the agent sent.
	cl := newCall(outer.ctx, fmt.Sprintf("nested/%d", tr.nested), tr, outer.sess)
	cl.parent, cl.depth = outer, outer.depth+1
	tr.calls[cl.id] = cl
	return cl, mcp.CallResult{}, nil
}

// closeInvoker ends cl's Invoker once its tool returned. A nested call the tool left running in
// another goroutine is stopped and waited for: cl is about to report its end and free the gate, so
// nothing it started may still act.
func (c *Controller) closeInvoker(cl *call) {
	c.mu.Lock()
	close(cl.over)
	for _, n := range cl.tr.calls {
		if n.parent == cl {
			n.cancel(errOuterDone)
		}
	}
	c.mu.Unlock()
	cl.nest <- struct{}{} // kept: callers that still wait for it see over closed
}
