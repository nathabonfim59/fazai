package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nathabonfim59/fazai/internal/mcp"
)

// Source adds tools to a Registry while it runs and can hide some of the Registry's own. The
// plugin manager is the one implementation. Methods are called from many goroutines, some with the
// controller's lock held: List and Hidden must be quick, in memory and never call back.
type Source interface {
	List() []mcp.Tool
	Hidden(name string) bool // a built-in tool of the Registry that is turned off
	// Prepare validates a call to one of List's tools, with no side effects. ok is false when name
	// is not one of them.
	Prepare(ctx context.Context, name string, args json.RawMessage) (p Prepared, ok bool, err error)
}

// Invoker runs another fazai tool on behalf of the running one, through the same admission,
// approval, takeover and step reporting as a call from the agent.
type Invoker func(ctx context.Context, name string, args json.RawMessage) (mcp.CallResult, error)

// ErrNoInvoker means the code runs outside a turn, where no tool may act.
var ErrNoInvoker = errors.New("tools can only be used while a request is running")

type invokerKey struct{}

// WithInvoker returns ctx carrying inv; the orchestrator sets it for every tool it runs.
func WithInvoker(ctx context.Context, inv Invoker) context.Context {
	return context.WithValue(ctx, invokerKey{}, inv)
}

// Invoke calls a tool through ctx's Invoker.
func Invoke(ctx context.Context, name string, args json.RawMessage) (mcp.CallResult, error) {
	inv, _ := ctx.Value(invokerKey{}).(Invoker)
	if inv == nil {
		return mcp.CallResult{}, ErrNoInvoker
	}
	return inv(ctx, name, args)
}
