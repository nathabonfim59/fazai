package plugin

import (
	"strings"

	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
)

// What a failed fazai.call or fazai.allow says about why, as the field kind of its error.
const (
	kindRefused = "refused" // the user said no or didn't answer
	kindStopped = "stopped" // the user took over, or the request ended
	kindFailed  = "failed"

	// Only from fazai.allow, which then doesn't ask.
	kindMissing   = "missing"    // there is no such file or folder
	kindOffLimits = "off_limits" // no plugin gets it
)

// The controller answers a refused or stopped call with one of these texts and nothing else to
// tell it by. TestCallKinds compares them with its source.
var (
	refusedTexts = []string{
		"The user denied this action; it was not performed.",
		"The user didn't answer the approval request in time; the action was not performed.",
	}
	stoppedTexts = []string{
		orchestrator.PausedText,
		"No task is running, so the action was not performed.",
		"The task was cancelled; the action was not performed.",
		"The action was cancelled.",
		"Takeover detection stopped working, so fazai stopped this action; it may be incomplete. Stop and wait.",
		"fazai can't watch the user's mouse and keyboard right now (takeover detection isn't working), so the action was not performed. Tell the user and stop.",
		"fazai couldn't confirm it released the keyboard and mouse, so the action was not performed. Stop and wait.",
	}
)

func callKind(res mcp.CallResult) string {
	text := resultLines(res)
	for _, s := range refusedTexts {
		if text == s {
			return kindRefused
		}
	}
	for _, s := range stoppedTexts {
		if text == s {
			return kindStopped
		}
	}
	return kindFailed
}

// resultLines is the text of a result.
func resultLines(res mcp.CallResult) string {
	var parts []string
	for _, p := range res.Content {
		if p.Type == "text" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// callError is a Lua error table { kind, message } that turns into its message as text.
func (in *instance) callError(c *lua.Call, kind, message string) error {
	if message == "" {
		message = "it failed"
	}
	t, meta := lua.NewTable(), lua.NewTable()
	text := func(v lua.Value) string {
		if e, ok := v.(*lua.Table); ok {
			v = e.Get("message")
		}
		s, _ := textOf(v)
		return s
	}
	err := setAll(t, "kind", kind, "message", message)
	if err == nil {
		err = setAll(meta,
			"__tostring", lua.NewFunction("tostring", func(c *lua.Call) ([]lua.Value, error) { return []lua.Value{text(c.Arg(0))}, nil }),
			"__concat", lua.NewFunction("concat", func(c *lua.Call) ([]lua.Value, error) {
				return []lua.Value{text(c.Arg(0)) + text(c.Arg(1))}, nil
			}))
	}
	if err == nil {
		_, err = c.Invoke(in.setMeta, t, meta)
	}
	if err != nil {
		return err
	}
	return &lua.Error{Value: t}
}
