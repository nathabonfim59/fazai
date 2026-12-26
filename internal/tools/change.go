package tools

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/ownproc"
)

// A change to fazai itself that something other than the user's own hand asked for: a command that
// calls fazai's socket, or a file that was edited while fazai wasn't looking. The user is asked in
// the usual approval, in yolo mode too.

// changeTool is the call that asks. It is never listed, and only works with the ticket Ask made
// for it, so neither the agent nor a plugin can use it by name.
const changeTool = "fazai_change"

// ErrNotAgreed means the user didn't agree to a Change.
var ErrNotAgreed = errors.New("the user didn't agree to it")

// ErrNoAnswer means nobody answered the question in time.
var ErrNoAnswer = errors.New("the user didn't answer in time")

// NoAnswerText is the result of a call whose approval ran out, as the orchestrator words it.
const NoAnswerText = "The user didn't answer the approval request in time; the action was not performed."

// Change is one question and what a yes does.
type Change struct {
	Title  string // "Turning on Notes"
	Detail string // full sentences: what will change, and who asks
	Run    func(ctx context.Context) error
}

type changeTicket struct {
	Change
	ran atomic.Bool
	err error // of Run; read it after ran
}

var changes struct {
	sync.Mutex
	open map[string]*changeTicket
}

// Ask puts c to the user through ctx's Invoker, and makes the change when they agree.
func Ask(ctx context.Context, c Change) error {
	t, key := &changeTicket{Change: c}, rand.Text()
	changes.Lock()
	if changes.open == nil {
		changes.open = map[string]*changeTicket{}
	}
	changes.open[key] = t
	changes.Unlock()
	defer func() {
		changes.Lock()
		delete(changes.open, key)
		changes.Unlock()
	}()
	args, err := json.Marshal(map[string]string{"ticket": key})
	if err != nil {
		return err
	}
	res, err := Invoke(ctx, changeTool, args)
	if err != nil {
		return err
	}
	if !t.ran.Load() {
		if len(res.Content) > 0 && res.Content[0].Text == NoAnswerText {
			return ErrNoAnswer
		}
		return ErrNotAgreed
	}
	return t.err
}

func prepareChange(raw json.RawMessage) (Prepared, error) {
	var args struct {
		Ticket string `json:"ticket"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return Prepared{}, unknownTool(changeTool)
	}
	changes.Lock()
	t := changes.open[args.Ticket]
	delete(changes.open, args.Ticket) // good for one call
	changes.Unlock()
	if t == nil {
		return Prepared{}, unknownTool(changeTool)
	}
	return Prepared{
		Step:              core.Step{Tool: changeTool, Title: t.Title, Detail: t.Detail},
		MandatoryApproval: true,
		AlwaysAsk:         true, // it outlasts the request
		Prose:             true,
		Run: func(ctx context.Context) (mcp.CallResult, error) {
			if err := ctx.Err(); err != nil {
				return mcp.CallResult{}, err
			}
			t.err = t.Change.Run(ctx)
			t.ran.Store(true)
			if t.err != nil {
				return mcp.CallResult{}, t.err
			}
			return textResult("Done."), nil
		},
	}, nil
}

// ErrFromCommand refuses a change that a command asked for where nobody can be asked: no request
// runs any more, or it can't be told which command it was.
var ErrFromCommand = errors.New("a command asked for this, and fazai can't ask you about it now; do it yourself, in fazai's window or a terminal")

// Guard makes a change that a process on fazai's socket wants. The user's own is made at once. One
// that comes from a command is first put to the user, whatever was approved before: a yes to a
// command is no yes to lasting rights. The command's time stands still meanwhile.
func Guard(ctx context.Context, from ownproc.Origin, c Change) error {
	if !from.Ours {
		return c.Run(ctx)
	}
	turn := from.Command.Context()
	if turn == nil {
		return ErrFromCommand
	}
	c.Detail += "\n" + from.Command.Name + " asked for this, not you."
	defer from.Command.Hold()()
	err := Ask(turn, c)
	if errors.Is(err, ErrNoInvoker) {
		return ErrFromCommand
	}
	return err
}
