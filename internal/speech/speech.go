package speech

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

const (
	// quietLimit is how long the microphone waits for silence.
	quietLimit = 150 * time.Millisecond
	// stopLimit is how long an engine may take to stop by itself before it has to kill what plays,
	// which must still fit in quietLimit.
	stopLimit = 110 * time.Millisecond
	// restAfter is how long after a turn the engine stays loaded for a follow-up.
	restAfter = 30 * time.Second
	// speakLimit ends a line whose engine hangs. The longest line takes about 30 s at half speed.
	speakLimit = time.Minute
	// statusLimit bounds Engine.Status, which should be quick.
	statusLimit = 2 * time.Second
	// closeLimit is how long Close waits for the engine.
	closeLimit = 2 * time.Second
)

const (
	defaultSpeed  = 100
	defaultVolume = 80
)

// Options connect a Speaker to the rest of fazai. The functions are called from the Speaker's own
// goroutines and without its lock, so they may take the controller's.
type Options struct {
	// Engine makes the engine of a kind; nil means this build doesn't have it. It must not block
	// or start anything: it is called with the Speaker's lock held.
	Engine   func(core.SpeakEngine) Engine
	Settings func() core.Settings
	State    func() core.State // the controller's state now, which may be ahead of the events
	Notice   func(text string) // shows one line in the capsule
	Changed  func()            // Health has a new answer; nil does nothing
}

// Speaker says what fazai is doing. It follows the controller's events on goroutines of its own
// and never makes the controller wait, with one exception: Quiet, before the microphone opens.
type Speaker struct {
	opt  Options
	wake chan struct{} // capacity 1: the worker looks again
	quit chan struct{}
	done chan struct{} // closed when the worker ended

	mu       sync.Mutex
	started  bool
	closed   bool
	set      core.Settings
	pace     pace
	cur      *playback // what the worker is speaking
	engine   Engine    // of engKind; nil when none is chosen or this build lacks it
	engKind  core.SpeakEngine
	retired  []Engine  // replaced engines the worker still has to close
	loaded   bool      // the engine spoke since its last Rest
	restAt   time.Time // when to Rest; zero while a turn runs
	quiet    bool      // set by Quiet until listening ended
	quietGen int       // counts Quiet calls
	state    core.State

	// The turn being spoken.
	conv      string
	turn      int
	looked    bool   // "Looking at the screen" was offered
	reply     string // the latest message, which is the answer unless a step follows it
	restarted bool   // the engine was restarted once
	muted     bool   // it failed again: silent until the next turn

	check    bool            // ask the engine for its Status before anything else
	status   string          // why the engine can't speak, "" when it can
	fault    string          // how it failed while speaking, until it speaks again
	noticed  map[string]bool // causes the user was told about in this run
	reported string          // the last Health
}

// playback is one Speak call.
type playback struct {
	eng     Engine
	cancel  context.CancelFunc
	done    chan struct{} // closed when Speak returned
	stopped chan struct{} // set once it is being stopped, closed when Engine.Stop returned
}

// New returns a Speaker that is silent until Start.
func New(opt Options) *Speaker {
	return &Speaker{opt: opt, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}), noticed: map[string]bool{}}
}

// Start follows events, which must come from a subscription made before the controller could be
// used, until they end or Close; it calls unsubscribe then.
func (s *Speaker) Start(events <-chan core.Event, unsubscribe func()) {
	set := s.opt.Settings()
	s.mu.Lock()
	if s.started || s.closed {
		s.mu.Unlock()
		unsubscribe()
		return
	}
	s.started = true
	s.set, s.check = set, true
	s.mu.Unlock()
	go s.work()
	go func() {
		defer unsubscribe()
		for {
			select {
			case <-s.quit:
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				s.handle(ev)
			}
		}
	}()
}

// Close stops at once and gives back the engine. A second call does nothing.
func (s *Speaker) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.pace.clear()
	s.haltLocked()
	started := s.started
	if s.engine != nil {
		s.retired = append(s.retired, s.engine)
		s.engine = nil
	}
	s.mu.Unlock()
	close(s.quit)
	if !started {
		s.closeRetired()
		return nil
	}
	t := time.NewTimer(closeLimit)
	defer t.Stop()
	select {
	case <-s.done:
		return nil
	case <-t.C:
		return errors.New("the voice engine did not stop in time")
	}
}

// Quiet silences fazai for the microphone: nothing new is spoken until listening ended, and it
// returns once nothing can be heard, or after 150 ms at most. It must be called before the
// recording starts, because the event that says fazai is listening may arrive too late.
func (s *Speaker) Quiet(ctx context.Context) {
	s.mu.Lock()
	s.quiet = true
	s.quietGen++
	s.pace.clear()
	p := s.haltLocked()
	s.mu.Unlock()
	if p == nil {
		return
	}
	t := time.NewTimer(quietLimit)
	defer t.Stop()
	for _, ch := range []<-chan struct{}{p.done, p.stopped} {
		select {
		case <-ch:
		case <-ctx.Done():
			return
		case <-t.C:
			slog.Warn("speech: the voice engine didn't stop before the microphone opened")
			return
		}
	}
}

// Health is "" when speech is off or works, else why it is silent, in words for the user. It asks
// the engine again, so what the user just fixed counts at once.
func (s *Speaker) Health(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, statusLimit)
	defer cancel()
	for {
		s.mu.Lock()
		if !speechOn(s.set) || s.closed {
			s.status, s.fault, s.reported = "", "", ""
			s.mu.Unlock()
			return ""
		}
		kind, eng := s.set.SpeakEngine, s.engineLocked()
		s.mu.Unlock()
		status := ""
		switch {
		case kind == core.SpeakNone:
			status = "no voice engine is chosen"
		case eng == nil:
			status = "this voice engine isn't available in this build"
		default:
			if err := eng.Status(ctx); err != nil {
				status = causeText(err.Error())
			}
		}
		s.mu.Lock()
		if !s.closed && (s.set.SpeakEngine != kind || !speechOn(s.set)) {
			s.mu.Unlock()
			continue // the answer is about an engine that was replaced meanwhile
		}
		s.status = status
		text := s.healthLocked()
		s.reported = text
		s.mu.Unlock()
		return text
	}
}

func (s *Speaker) healthLocked() string {
	switch {
	case s.set.SpeakEngine == core.SpeakNone:
		return "Nothing is spoken because no voice engine is chosen. Choose one in Settings"
	case s.status != "":
		return silentText(s.status)
	case s.fault != "":
		return silentText(s.fault)
	}
	return ""
}

func silentText(cause string) string {
	return "Speech is off for now: " + cause + ". Choose another in Settings"
}

// causeText makes an engine's reason fit inside a sentence.
func causeText(s string) string {
	if s = strings.TrimRight(plain(s), ". "); s == "" {
		return "the voice engine isn't ready"
	}
	return s
}

func speechOn(set core.Settings) bool { return set.SpeakSteps || set.SpeakReplies }

// engineLocked is the engine of the current settings: made when first needed, never another kind.
func (s *Speaker) engineLocked() Engine {
	want := s.set.SpeakEngine
	if !speechOn(s.set) || s.closed {
		want = core.SpeakNone
	}
	if want == s.engKind {
		return s.engine
	}
	if s.engine != nil {
		s.retired = append(s.retired, s.engine)
	}
	s.engine, s.engKind, s.loaded = nil, want, false
	if want != core.SpeakNone {
		s.engine = s.opt.Engine(want)
	}
	return s.engine
}

// handle takes one event of the controller.
func (s *Speaker) handle(ev core.Event) {
	if core.Droppable(ev.Kind) {
		return
	}
	now := time.Now()
	switch ev.Kind {
	case core.EvSettings:
		s.settings(s.opt.Settings())
		return
	case core.EvState:
		s.listeningEnded(ev.State)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	defer s.wakeWorker()
	switch ev.Kind {
	case core.EvState:
		s.stateLocked(now, ev)
	case core.EvConversationReset:
		s.reply = ""
		s.hushLocked()
	case core.EvAssistantMessage:
		s.reply = ev.Text
	case core.EvStepStarted:
		s.reply = "" // what came before a step was not the answer
		if s.set.SpeakSteps {
			s.offerLocked(now, lineOf(ev))
		}
	case core.EvStepFinished:
		if ev.Step != nil {
			s.pace.ended(now, ev.Step.ID)
		}
	case core.EvApprovalRequested, core.EvError:
		if s.set.SpeakSteps {
			s.offerLocked(now, lineOf(ev))
		}
	case core.EvApprovalResolved:
		if ev.Approval != nil {
			s.pace.answered(ev.Approval.ID)
		}
	case core.EvTurnDone:
		if ev.Usage != nil && ev.Usage.Cancelled {
			s.reply = ""
			s.hushLocked()
			return
		}
		if s.set.SpeakReplies {
			text := replyText(s.reply)
			// Nobody can hear a reply in a language without a likely voice.
			if lang := guessLang(text, s.set.Language); text != "" && lang != "" {
				s.offerLocked(now, line{kind: kindReply, text: text, lang: lang})
			}
		}
		s.reply = ""
	}
}

func (s *Speaker) stateLocked(now time.Time, ev core.Event) {
	s.state = ev.State
	if !ev.State.Busy() {
		s.restAt = now.Add(restAfter)
	} else {
		s.restAt = time.Time{}
		if ev.Turn != s.turn || ev.Conversation != s.conv {
			s.conv, s.turn = ev.Conversation, ev.Turn
			s.looked, s.reply, s.restarted, s.muted = false, "", false, false
			s.pace.clear() // it belongs to the turn before
			s.check = speechOn(s.set)
		}
	}
	switch ev.State {
	case core.StateListening, core.StateTranscribing, core.StatePaused, core.StateIdle:
		s.hushLocked()
	}
}

// listeningEnded lifts Quiet's block once the controller really stopped listening. The event alone
// can't say so: one from before Quiet may still have been on its way, so it asks the controller.
func (s *Speaker) listeningEnded(st core.State) {
	s.mu.Lock()
	quiet, gen := s.quiet, s.quietGen
	s.mu.Unlock()
	if !quiet || listening(st) || listening(s.opt.State()) {
		return
	}
	s.mu.Lock()
	if s.quietGen == gen { // else another dictation began since
		s.quiet = false
	}
	s.mu.Unlock()
}

func listening(st core.State) bool {
	return st == core.StateListening || st == core.StateTranscribing
}

// silentLocked reports whether nothing may be spoken now.
func (s *Speaker) silentLocked() bool {
	return s.closed || s.quiet || listening(s.state) || s.state == core.StatePaused
}

func (s *Speaker) settings(set core.Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.set
	s.set = set
	if s.closed {
		return
	}
	if set.SpeakEngine != old.SpeakEngine || speechOn(set) != speechOn(old) {
		s.hushLocked()
		// Another engine, or the user's new yes to this one: earlier trouble says nothing about it.
		s.status, s.fault, s.restarted, s.muted = "", "", false, false
		s.check = true
	} else if old.SpeakSteps && !set.SpeakSteps || old.SpeakReplies && !set.SpeakReplies {
		s.hushLocked()
	}
	s.wakeWorker()
}

func (s *Speaker) offerLocked(now time.Time, l line) {
	if s.silentLocked() || l.kind == kindNone {
		return
	}
	if l.kind == kindLook {
		if s.looked {
			return
		}
		s.looked = true
	}
	if s.pace.offer(now, l) {
		s.haltLocked()
	}
}

// hushLocked stops what plays and drops what waits.
func (s *Speaker) hushLocked() {
	s.pace.clear()
	s.haltLocked()
}

// haltLocked begins to stop what plays and returns it, or nil when nothing plays. The worker says
// nothing else before both of its channels are closed.
func (s *Speaker) haltLocked() *playback {
	p := s.cur
	if p == nil || p.stopped != nil {
		return p
	}
	stopped := make(chan struct{})
	p.stopped = stopped
	// Speak may not have reached the engine yet, and then Stop finds nothing to stop: a cancelled
	// ctx keeps it from starting.
	p.cancel()
	go func() {
		defer close(stopped)
		ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
		defer cancel()
		if err := p.eng.Stop(ctx); err != nil {
			slog.Warn("speech: stopping the voice engine", "err", err)
		}
	}()
	return p
}

func (s *Speaker) wakeWorker() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// work is the only goroutine that calls Speak, Rest and Close, so none of them overlap.
func (s *Speaker) work() {
	defer close(s.done)
	defer s.closeRetired()
	for {
		wait, ok := s.step()
		if ok {
			continue
		}
		var timer <-chan time.Time
		if wait > 0 {
			timer = time.After(wait)
		}
		select {
		case <-s.wake:
		case <-timer:
		case <-s.quit:
			return
		}
	}
}

// step does the next thing there is to do. ok is false when there is nothing, for wait (0: until
// something happens).
func (s *Speaker) step() (wait time.Duration, ok bool) {
	s.closeRetired()
	now := time.Now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, false
	}
	eng := s.engineLocked()
	if len(s.retired) > 0 {
		s.mu.Unlock()
		return 0, true
	}
	if s.check {
		s.check = false
		before := s.reported
		s.mu.Unlock()
		if s.Health(context.Background()) != before {
			s.changed()
		}
		return 0, true
	}
	l, ready, wait := s.pace.next(now)
	switch {
	case ready:
		s.speakLocked(eng, l) // unlocks
		return 0, true
	case !s.loaded || s.restAt.IsZero():
	case !now.Before(s.restAt):
		s.loaded = false
		s.mu.Unlock()
		eng.Rest()
		return 0, true
	default:
		if d := s.restAt.Sub(now); wait == 0 || d < wait {
			wait = d
		}
	}
	s.mu.Unlock()
	return wait, false
}

func (s *Speaker) changed() {
	if s.opt.Changed != nil {
		s.opt.Changed()
	}
}

func (s *Speaker) closeRetired() {
	s.mu.Lock()
	old := s.retired
	s.retired = nil
	s.mu.Unlock()
	for _, e := range old {
		if err := e.Close(); err != nil {
			slog.Warn("speech: closing the voice engine", "err", err)
		}
	}
}

// speakLocked speaks l and handles a failure. It is called with mu held and releases it.
func (s *Speaker) speakLocked(eng Engine, l line) {
	if s.silentLocked() || s.muted || s.status != "" || eng == nil {
		s.pace.finished()
		text := ""
		// Without a chosen engine nothing failed: Health says what to do.
		if s.status != "" && s.engKind != core.SpeakNone && !s.silentLocked() {
			text = s.noticeLocked(s.status)
		}
		s.mu.Unlock()
		s.notice(text)
		return
	}
	u := utterance(s.set, l)
	ctx, cancel := context.WithTimeout(context.Background(), speakLimit)
	defer cancel()
	p := &playback{eng: eng, cancel: cancel, done: make(chan struct{})}
	s.cur, s.loaded = p, true
	s.mu.Unlock()

	err := context.Canceled
	if ctx.Err() == nil {
		err = eng.Speak(ctx, u)
	}
	hung := errors.Is(ctx.Err(), context.DeadlineExceeded)
	close(p.done)

	s.mu.Lock()
	s.cur = nil
	s.pace.finished()
	stopped := p.stopped
	switch {
	case stopped != nil:
		// Whatever Speak said, it was told to stop. A Stop that is still at work must not hit the
		// next line.
		s.mu.Unlock()
		<-stopped
	case hung:
		s.failedLocked(eng, l, errors.New("the voice engine hung")) // unlocks
	case err == nil:
		fixed := s.fault != ""
		s.fault = ""
		s.check = s.check || fixed
		s.mu.Unlock()
	case errors.Is(err, ErrStopped), errors.Is(err, ErrNoVoice):
		s.mu.Unlock()
	default:
		s.failedLocked(eng, l, err) // unlocks
	}
}

// failedLocked restarts the same engine once per turn. When it fails again fazai says so and stays
// silent for the rest of the turn; no other engine takes over. Called with mu held, releases it.
func (s *Speaker) failedLocked(eng Engine, l line, err error) {
	slog.Warn("speech: the voice engine failed", "engine", string(s.engKind), "err", err)
	if !s.restarted {
		s.restarted = true
		s.loaded = false
		s.mu.Unlock()
		eng.Rest() // the next Speak starts it afresh
		s.mu.Lock()
		if !s.silentLocked() && s.engine == eng {
			s.pace.retry(time.Now(), l)
		}
		s.mu.Unlock()
		return
	}
	kind := s.engKind
	s.mu.Unlock()
	before := s.healthNow()
	now := s.Health(context.Background()) // the engine may know why
	s.mu.Lock()
	text := ""
	if s.engKind == kind && s.set.SpeakEngine == kind && speechOn(s.set) {
		s.muted = true
		s.pace.clear()
		cause := s.status
		if cause == "" {
			cause = "the voice engine stopped working"
			s.fault = cause
		}
		text = s.noticeLocked(cause)
		now = s.healthLocked()
		s.reported = now
	}
	s.mu.Unlock()
	s.notice(text)
	if now != before {
		s.changed()
	}
}

func (s *Speaker) healthNow() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reported
}

// noticeLocked returns the notice for a cause, or "" when the user already saw it in this run.
func (s *Speaker) noticeLocked(cause string) string {
	key := string(s.engKind) + ": " + cause
	if s.noticed[key] {
		return ""
	}
	s.noticed[key] = true
	return silentText(cause)
}

func (s *Speaker) notice(text string) {
	if text != "" && s.opt.Notice != nil {
		s.opt.Notice(text)
	}
}

func utterance(set core.Settings, l line) Utterance {
	u := Utterance{Text: l.text, Lang: l.lang, Voice: set.SpeakVoiceEN, Speed: set.SpeakSpeed, Volume: set.SpeakVolume}
	if l.lang == "pt" {
		u.Voice = set.SpeakVoicePT
	}
	if u.Speed == 0 {
		u.Speed = defaultSpeed
	}
	if u.Volume == 0 {
		u.Volume = defaultVolume
	}
	return u
}
