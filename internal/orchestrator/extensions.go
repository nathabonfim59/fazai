package orchestrator

import "context"

// Extensions is how plugins take part in turns. nil means there are none.
type Extensions interface {
	// Match returns the action for a request a plugin handles without an agent. It is called with
	// the controller locked: quick, in memory, never calling back.
	Match(text string) (LocalAction, bool)
	// TurnContext returns extra text for the agent's copy of this request ("" for none). The
	// history and the HUD never show it. Called unlocked; ctx is bounded.
	TurnContext(ctx context.Context, text string) string
	// Guidance is added to the system prompt of every new agent process. Called locked.
	Guidance() string
	// Revision changes whenever the tool list or Guidance does; a process started under another
	// revision is replaced before the next turn. Called locked.
	Revision() uint64
}

// LocalAction is a turn that runs without an agent, so it costs no tokens.
type LocalAction struct {
	Title string // for errors and logs: `the "next" phrase of Gallery`
	// Run does the work. tools.Invoke works with its ctx, which ends on Esc, cancel or takeover.
	Run func(ctx context.Context) (LocalResult, error)
}

// LocalResult is how a LocalAction ends. With Ask set the turn goes on with the agent, which gets
// Ask instead of what the user said; otherwise the turn is done and Say (may be empty) is shown.
type LocalResult struct {
	Say string
	Ask string
}
