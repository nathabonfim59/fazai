package orchestrator

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// PausedText is the tool result for every call refused or stopped by a takeover pause.
const PausedText = "The user took over the mouse/keyboard; the action was not performed. Stop and wait."

const (
	noTaskText      = "No task is running, so the action was not performed."
	cancelledText   = "The task was cancelled; the action was not performed."
	deniedText      = "The user denied this action; it was not performed."
	expiredText     = "The user didn't answer the approval request in time; the action was not performed."
	watcherDownText = "fazai can't watch the user's mouse and keyboard right now (takeover detection isn't working), so the action was not performed. Tell the user and stop."
	releaseText     = "fazai couldn't confirm it released the keyboard and mouse, so the action was not performed. Stop and wait."
	tooManyText     = "This conversation made too many tool calls; ask the user to start a new conversation."
	noWatchNotice   = "Takeover detection is off: fazai won't stop if you touch the mouse or keyboard."
	strayCmdNotice  = "fazai couldn't stop a command it started; it may still be running."

	// maxRequestIDs bounds the IDs (and tombstones) one session records.
	maxRequestIDs = 4096
	maxIDLen      = 128
)

// stopCause is why an admitted call's context was cancelled; text is its tool result.
type stopCause struct{ text, step string }

func (e *stopCause) Error() string { return e.text }

var (
	errPaused        = &stopCause{PausedText, "Stopped: you took over"}
	errUnhealthy     = &stopCause{"Takeover detection stopped working, so fazai stopped this action; it may be incomplete. Stop and wait.", "Stopped: takeover detection failed"}
	errToolCancelled = &stopCause{"The action was cancelled.", "Cancelled"}
)

// errCallDone is the cause a finished call's context is cancelled with; it is not a stop.
var errCallDone = errors.New("orchestrator: call finished")

// call is one admitted tools.call. Its context descends from the turn it was admitted in; a
// tracked worker runs it and closes done once its effect and bookkeeping are over.
type call struct {
	id       string
	tr       *turn
	sess     *session
	ctx      context.Context
	cancel   context.CancelCauseFunc
	done     chan struct{}
	running  bool // between StepStarted and the effect's return
	mutating bool
	covered  bool // a release batch already waits for this effect

	// Nesting: the tool this call runs may call others through its Invoker (see nested.go). A
	// local turn's action is a call too, without a session or a step of its own (see local.go).
	parent  *call           // the call whose tool made this one; nil for the agent's own calls
	depth   int             // how many calls are above this one
	nest    chan struct{}   // one nested call at a time
	over    chan struct{}   // closed once Run returned: its Invoker refuses from then on
	nested  bool            // a nested step ran, so the agent's grounding may be out of date
	refused bool            // the user denied this call or didn't answer
	halted  *mcp.CallResult // the answer to every further nested call, after one was refused
}

// restState is the state to go back to when this call's step or approval ends: still acting while
// the tool that made it runs, else thinking.
func (cl *call) restState() core.State {
	for p := cl.parent; p != nil; p = p.parent {
		if p.running {
			return core.StateActing
		}
	}
	return core.StateThinking
}

// within reports whether cl is outer or was made, directly or not, by outer's tool.
func (cl *call) within(outer *call) bool {
	for p := cl; p != nil; p = p.parent {
		if p == outer {
			return true
		}
	}
	return false
}

// stopped reports whether the call was stopped (paused, cancelled, stale) rather than finished.
func (cl *call) stopped() bool {
	return cl.ctx.Err() != nil && !errors.Is(context.Cause(cl.ctx), errCallDone)
}

// approvalWait is the approval a call is blocked on; it is resolved exactly once.
type approvalWait struct {
	a       core.Approval // a.Outcome is set once it is resolved
	step    core.Step
	call    *call
	acts    bool
	decided chan struct{}
}

func errResult(text string) mcp.CallResult {
	return mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: text}}, IsError: true}
}

func interrupted(cl *call) mcp.CallResult {
	var sc *stopCause
	if errors.As(context.Cause(cl.ctx), &sc) {
		return errResult(sc.text)
	}
	return errResult(cancelledText)
}

func validRequestID(id string) bool {
	if id == "" || len(id) > maxIDLen {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == ':':
		default:
			return false
		}
	}
	return true
}

// authorizedLocked returns the current session when capability matches it and its init was
// verified.
func (c *Controller) authorizedLocked(capability string) (*session, error) {
	if c.closed {
		return nil, ErrClosed
	}
	s := c.sess
	if s == nil || s.revoked || !s.verified || capability == "" ||
		subtle.ConstantTimeCompare([]byte(capability), []byte(s.capability)) != 1 {
		return nil, ErrUnauthorized
	}
	return s, nil
}

// ListTools returns the tool descriptors for tools/list. While a session exists it is the list
// captured when its process started: plugins can come and go at any time, and Codex and OpenCode
// must be offered exactly the inventory their init is checked against.
func (c *Controller) ListTools() []mcp.Tool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sess != nil {
		return slices.Clone(c.sess.tools)
	}
	return c.deps.Tools.List()
}

// CallTool runs one tools.call from the MCP proxy. A Go error means the call was refused before
// admission (bad capability or request ID); every admitted outcome is a tool result. The work
// runs on a tracked worker, and the handler returns as soon as the call is stopped (pause,
// cancel, takeover failure) even if a desktop call is still blocked: MCP never waits on it.
func (c *Controller) CallTool(ctx context.Context, p mcp.CallParams) (mcp.CallResult, error) {
	c.mu.Lock()
	cl, res, err := c.admitLocked(p, ctx.Err() != nil)
	if cl == nil {
		c.mu.Unlock()
		return res, err
	}
	out := make(chan mcp.CallResult, 1)
	c.spawnLocked(func() {
		r := c.runCall(cl, p)
		// Bookkeeping first: once Claude sees the result, its ID is already spent (a cancel
		// or replay racing the reply is stale), then deliver.
		c.finishCall(cl)
		out <- r
	})
	c.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { cl.cancel(errToolCancelled) })
	defer stop()
	select {
	case r := <-out:
		if cl.stopped() {
			return interrupted(cl), nil
		}
		return r, nil
	case <-cl.ctx.Done():
		if !cl.stopped() {
			return <-out, nil // finished: the worker sends right after finishCall
		}
		return interrupted(cl), nil
	}
}

func (c *Controller) admitLocked(p mcp.CallParams, callerGone bool) (*call, mcp.CallResult, error) {
	s, err := c.authorizedLocked(p.Session)
	if err != nil {
		return nil, mcp.CallResult{}, err
	}
	if !validRequestID(p.RequestID) {
		return nil, mcp.CallResult{}, ErrBadRequest
	}
	if _, seen := s.ids[p.RequestID]; seen {
		return nil, mcp.CallResult{}, ErrStaleRequest
	}
	if len(s.ids) >= maxRequestIDs {
		return nil, errResult(tooManyText), nil
	}
	tr := c.cur
	switch {
	case callerGone:
		s.ids[p.RequestID] = idCancelled
		return nil, errResult(errToolCancelled.text), nil
	case tr == nil || tr.phase != phaseAgent:
		s.ids[p.RequestID] = idDone
		return nil, errResult(noTaskText), nil
	case tr.paused:
		s.ids[p.RequestID] = idDone
		return nil, errResult(PausedText), nil
	case s.active != tr:
		// Only the Claude Turn running for the current turn may act; an interrupted earlier
		// Turn on the same warm process can't inject into this one.
		s.ids[p.RequestID] = idDone
		return nil, errResult(noTaskText), nil
	}
	cl := newCall(tr.ctx, p.RequestID, tr, s)
	s.ids[cl.id] = idLive
	s.live[cl.id] = cl
	tr.calls[cl.id] = cl
	tr.agentTool = true
	return cl, mcp.CallResult{}, nil
}

func (c *Controller) finishCall(cl *call) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(cl.tr.calls, cl.id)
	delete(c.effects, cl)
	if s := cl.sess; cl.parent == nil && s.ids != nil {
		if s.ids[cl.id] == idLive {
			s.ids[cl.id] = idDone
		}
		delete(s.live, cl.id)
	}
	cl.cancel(errCallDone)
	close(cl.done)
}

// runCall runs one admitted call once the calls before it finished.
func (c *Controller) runCall(cl *call, p mcp.CallParams) mcp.CallResult {
	tr := cl.tr
	select {
	case tr.gate <- struct{}{}:
		defer func() { <-tr.gate }()
	case <-cl.ctx.Done():
		return interrupted(cl)
	}
	return c.execCall(cl, p.Name, p.Arguments)
}

// execCall prepares, approves and runs one call, rechecking admission after every wait and
// immediately before the effect. A stopped call never reports success. The caller made sure no
// other call of the turn runs, except the ones cl is nested in.
func (c *Controller) execCall(cl *call, name string, args json.RawMessage) mcp.CallResult {
	tr := cl.tr
	if r, stop := c.check(cl, false); stop {
		return r
	}
	prep, err := c.deps.Tools.Prepare(cl.ctx, name, args)
	if cl.stopped() {
		return interrupted(cl)
	}
	if err != nil {
		return errResult(err.Error())
	}
	acts := prep.Mutates || prep.RequiresTakeover
	if acts {
		// Effects of a paused or ended turn must finish and input be released first.
		c.mu.Lock()
		if tr.local != nil {
			tr.localActs = true // from here on the user's own input stops the turn
		}
		var rel chan struct{}
		if c.releasePendingLocked() {
			rel = c.rel.batch.done
		}
		c.mu.Unlock()
		if rel != nil {
			select {
			case <-rel:
			case <-cl.ctx.Done():
				return interrupted(cl)
			}
		}
	}

	c.mu.Lock()
	if r, stop := c.checkLocked(cl, acts); stop {
		c.mu.Unlock()
		return r
	}
	c.stepSeqLocked(tr, &prep.Step)
	step := prep.Step
	if c.needsApprovalLocked(prep) {
		aw := c.requestApprovalLocked(cl, step, prep, acts)
		c.mu.Unlock()
		if r, stop := c.awaitApproval(cl, aw, acts); stop {
			return r
		}
		// awaitApproval rechecked everything and returns with mu held.
	}
	// An annotation clear from an ended or paused turn must reach the UI before this step can
	// draw (a pulse, an annotation) or it would erase it.
	if r, stop := c.settleOverlayLocked(cl, acts); stop {
		if c.state == core.StateWaiting {
			c.setStateLocked(cl.restState(), "")
		}
		c.mu.Unlock()
		return r
	}
	// mu is held from the last check to the step start; Run follows right after, and any later
	// stop reaches it through cl.ctx.
	step.Status = core.StepRunning
	step.Start = c.now()
	cl.running = true
	cl.mutating = acts
	c.effects[cl] = struct{}{}
	tr.steps++
	if acts {
		tr.acted = true
	}
	if cl.parent != nil {
		cl.root().nested = true
	}
	if c.state != core.StateActing { // a nested step starts while its outer one is acting
		c.setStateLocked(core.StateActing, "")
	}
	c.emitLocked(core.Event{Kind: core.EvStepStarted, Step: copyStep(&step)})
	c.mu.Unlock()

	res, err := prep.Run(tools.EndBehind(tools.WithInvoker(cl.ctx, c.invoker(cl)), c.endBehind))
	c.closeInvoker(cl)

	c.mu.Lock()
	defer c.mu.Unlock()
	cl.running = false
	stopped := cl.stopped()
	if acts && !cl.covered && (stopped || err != nil || res.IsError) {
		// An interrupted or failed input may have left a key or button down: release it before
		// the gate admits the next effect, which waits for this batch.
		c.releaseInputLocked()
	}
	var ke *tools.GroupKillError
	if errors.As(err, &ke) && (stopped || !c.currentLocked(tr)) {
		// The stop result below (or the dropped result of an ended turn) hides the error, but
		// the command may still be running: tell the user, without the diagnostics. A failure
		// that isn't a stop already shows in its step.
		c.problemLocked(strayCmdNotice) // after Close began: in Close's error
	}
	if !c.currentLocked(tr) {
		return interrupted(cl)
	}
	if cl.parent == nil && cl.nested {
		// A nested screenshot or element list replaced the one the agent last saw, and it never
		// got the new one: its next pointer call must not be mapped through that.
		c.deps.Tools.Reset()
	}
	step.End = c.now()
	out := res
	switch {
	case stopped:
		// Even a completed effect reports the stop: the result (a screenshot, say) is stale.
		step.Status = core.StepFailed
		step.Error = "Cancelled"
		var sc *stopCause
		if errors.As(context.Cause(cl.ctx), &sc) {
			step.Error = sc.step
		}
		out = interrupted(cl)
	case err != nil:
		step.Status = core.StepFailed
		step.Error = err.Error()
		out = errResult(err.Error())
	case res.IsError:
		step.Status = core.StepFailed
		step.Error = failureSummary(res)
	default:
		step.Status = core.StepOK
	}
	c.addMessageLocked(core.Message{Role: core.RoleStep, Step: &step})
	c.emitLocked(core.Event{Kind: core.EvStepFinished, Step: copyStep(&step)})
	if rest := cl.restState(); c.state == core.StateActing && rest != core.StateActing {
		c.setStateLocked(rest, "")
	}
	return out
}

// endBehind watches a stopped command's programs end. The turn doesn't wait for them, and neither
// does the next one: they hold no input of fazai's, and every command ends only its own. Close
// does wait, for its usual time: a call runs on a tracked worker, so adding one here is safe even
// while Close waits, when spawnLocked would refuse.
func (c *Controller) endBehind(over <-chan error) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		var ke *tools.GroupKillError
		if errors.As(<-over, &ke) {
			c.mu.Lock()
			c.problemLocked(strayCmdNotice)
			c.mu.Unlock()
		}
	}()
}

// maxFailureSummary bounds a failed step's text, in characters.
const maxFailureSummary = 300

// failureSummary is what a failed step says: the first line of the result's text. The step is
// shown, saved in the history and handed to a replacement agent, while the rest of the text can
// be anything the tool read, such as a command's whole output with a secret in it. The agent that
// made the call still gets the full result.
func failureSummary(r mcp.CallResult) string {
	for _, b := range r.Content {
		if b.Type != "text" {
			continue
		}
		line, _, _ := strings.Cut(strings.TrimSpace(b.Text), "\n")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if n := []rune(line); len(n) > maxFailureSummary {
			line = string(n[:maxFailureSummary]) + "…"
		}
		return line
	}
	return "Failed"
}

func (c *Controller) stepSeqLocked(tr *turn, s *core.Step) {
	tr.seq++
	s.ID = fmt.Sprintf("step-%d-%d", tr.no, tr.seq)
}

func (c *Controller) check(cl *call, acts bool) (mcp.CallResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkLocked(cl, acts)
}

// checkLocked decides whether an admitted call may still go ahead: its turn, session and
// context are current, nothing is paused and, for an acting tool, held input was released and
// the takeover watcher is healthy (or the user turned that requirement off).
func (c *Controller) checkLocked(cl *call, acts bool) (mcp.CallResult, bool) {
	tr := cl.tr
	if !c.currentLocked(tr) || cl.ctx.Err() != nil {
		return interrupted(cl), true
	}
	if tr.paused {
		return errResult(PausedText), true
	}
	if s := cl.sess; s == nil {
		// A local turn has no session: its calls are good while its action runs.
		if tr.local == nil || !cl.within(tr.local) {
			return errResult(noTaskText), true
		}
	} else if s.revoked || c.sess != s || s.active != tr {
		return errResult(noTaskText), true
	}
	if !acts {
		return mcp.CallResult{}, false
	}
	if c.rel.failed != "" || c.releasePendingLocked() {
		return errResult(releaseText), true
	}
	if !c.takeoverOKLocked() {
		if c.settings.NeedTakeover {
			return errResult(watcherDownText), true
		}
		if !tr.noWatchNote {
			tr.noWatchNote = true
			c.noticeLocked(noWatchNotice)
		}
	}
	return mcp.CallResult{}, false
}

func (c *Controller) needsApprovalLocked(p tools.Prepared) bool {
	if p.AlwaysAsk {
		return true
	}
	if c.settings.Approvals == core.ApproveYolo {
		return false // yolo asks for nothing else, not even a mandatory run_command approval
	}
	if p.MandatoryApproval {
		return true
	}
	switch c.settings.Approvals {
	case core.ApproveEverything:
		return p.Mutates || p.Consequential
	case core.ApproveConsequential:
		return p.Consequential
	}
	return false
}

func (c *Controller) requestApprovalLocked(cl *call, step core.Step, p tools.Prepared, acts bool) *approvalWait {
	a := core.Approval{
		ID:      newID("ap"),
		StepID:  step.ID,
		Detail:  step.Detail,
		Prose:   p.Prose,
		How:     step.How,
		Note:    step.Note,
		Expires: c.now().Add(c.t.ApprovalTimeout),
	}
	if a.Detail == "" {
		a.Detail = step.Title
	}
	switch {
	case p.AlwaysAsk:
		a.Title, a.Risk = "Allow this for good?", "It stays after this request, so fazai asks in Yolo mode too"
	case p.MandatoryApproval && p.FromSource:
		a.Title, a.Risk = "Allow this action?", "It comes from a plugin that asks every time"
	case p.MandatoryApproval:
		a.Title, a.Risk = "Run this command?", "It runs a command on your computer"
	case p.Consequential:
		a.Title, a.Risk = "Allow this action?", "It may send, delete, buy, submit or post something for you"
	default:
		a.Title, a.Risk = "Allow this step?", "You asked to approve every step that changes something"
	}
	aw := &approvalWait{a: a, step: step, call: cl, acts: acts, decided: make(chan struct{})}
	c.pending = aw
	c.setStateLocked(core.StateWaiting, "")
	c.emitLocked(core.Event{Kind: core.EvApprovalRequested, Approval: copyApproval(&a)})
	return aw
}

// awaitApproval blocks the call until the user answers, the approval's deadline passes or the
// call is stopped. When the call may go on it returns with mu held and stop false.
func (c *Controller) awaitApproval(cl *call, aw *approvalWait, acts bool) (mcp.CallResult, bool) {
	t := time.NewTimer(max(0, aw.a.Expires.Sub(c.now())))
	select {
	case <-aw.decided:
	case <-t.C:
	case <-cl.ctx.Done():
	}
	t.Stop()
	c.mu.Lock()
	if !c.currentLocked(cl.tr) {
		c.mu.Unlock()
		return interrupted(cl), true
	}
	if aw.a.Outcome == core.ApprovalPending {
		outcome := core.ApprovalExpired
		if cl.ctx.Err() != nil {
			outcome = core.ApprovalDenied
		}
		c.resolveLocked(aw, outcome)
	}
	if aw.a.Outcome != core.ApprovalAllowed {
		cl.refused = true
		c.mu.Unlock()
		switch {
		case cl.ctx.Err() != nil:
			return interrupted(cl), true
		case aw.a.Outcome == core.ApprovalExpired:
			return errResult(expiredText), true
		}
		return errResult(deniedText), true
	}
	if r, stop := c.checkLocked(cl, acts); stop {
		if c.state == core.StateWaiting {
			c.setStateLocked(cl.restState(), "")
		}
		c.mu.Unlock()
		return r, true
	}
	return mcp.CallResult{}, false
}

// resolveLocked records the answer to aw once. A denial finishes its step as denied.
func (c *Controller) resolveLocked(aw *approvalWait, outcome core.ApprovalOutcome) {
	if aw.a.Outcome != core.ApprovalPending {
		return
	}
	aw.a.Outcome = outcome
	close(aw.decided)
	if c.pending == aw {
		c.pending = nil
	}
	c.emitLocked(core.Event{Kind: core.EvApprovalResolved, Approval: copyApproval(&aw.a)})
	if outcome == core.ApprovalAllowed {
		return
	}
	st := aw.step
	st.Status = core.StepDenied
	st.Start = c.now() // it never ran: it starts and ends with the answer
	st.End = st.Start
	if outcome == core.ApprovalExpired {
		st.Error = "No answer in time"
	}
	c.addMessageLocked(core.Message{Role: core.RoleStep, Step: &st})
	c.emitLocked(core.Event{Kind: core.EvStepFinished, Step: copyStep(&st)})
	if c.state == core.StateWaiting {
		c.setStateLocked(aw.call.restState(), "")
	}
}

// Answer resolves the pending approval with this exact ID; stale or repeated answers are ignored.
func (c *Controller) Answer(approvalID string, allow bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	aw := c.pending
	if c.closed || aw == nil || aw.a.Outcome != core.ApprovalPending || aw.a.ID != approvalID {
		return
	}
	if !c.now().Before(aw.a.Expires) {
		// Too late, even if the timer hasn't fired yet.
		c.resolveLocked(aw, core.ApprovalExpired)
		return
	}
	outcome := core.ApprovalDenied
	if allow {
		outcome = core.ApprovalAllowed
	}
	c.resolveLocked(aw, outcome)
}

// CancelTool handles the proxy's private tools.cancel: it cancels only the matching admitted
// call and denies its pending approval. An unknown ID under the current capability is
// tombstoned (the call may still arrive) and reported stale, like a finished one.
func (c *Controller) CancelTool(p mcp.CancelParams) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := c.authorizedLocked(p.Session)
	if err != nil {
		return err
	}
	if !validRequestID(p.RequestID) {
		return ErrBadRequest
	}
	st, seen := s.ids[p.RequestID]
	if !seen {
		if len(s.ids) < maxRequestIDs {
			s.ids[p.RequestID] = idCancelled
		}
		return ErrStaleRequest
	}
	if st != idLive {
		return ErrStaleRequest
	}
	s.ids[p.RequestID] = idCancelled
	if cl := s.live[p.RequestID]; cl != nil {
		cl.cancel(errToolCancelled)
		// The approval may belong to a call its tool made.
		if aw := c.pending; aw != nil && aw.call.within(cl) && c.currentLocked(cl.tr) {
			c.resolveLocked(aw, core.ApprovalDenied)
		}
	}
	return nil
}
