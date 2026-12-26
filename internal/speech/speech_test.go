package speech_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/fake"
)

// rig is a Speaker on a scripted controller. It runs in a synctest bubble, so time is fake and
// synctest.Wait returns once every goroutine is idle.
type rig struct {
	t       *testing.T
	sp      *speech.Speaker
	bus     core.Bus
	engines map[core.SpeakEngine]*fake.Engine

	mu      sync.Mutex
	set     core.Settings
	state   core.State
	turn    int
	notices []string
	changed int
	made    []core.SpeakEngine
}

func speakSteps() core.Settings {
	s := core.DefaultSettings()
	s.SpeakSteps, s.SpeakEngine = true, core.SpeakSystem
	return s
}

func run(t *testing.T, set core.Settings, fn func(r *rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := &rig{t: t, set: set, state: core.StateIdle, engines: map[core.SpeakEngine]*fake.Engine{core.SpeakSystem: {}, core.SpeakLocal: {}}}
		r.sp = speech.New(speech.Options{
			Engine: func(k core.SpeakEngine) speech.Engine {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.made = append(r.made, k)
				if e := r.engines[k]; e != nil {
					return e
				}
				return nil
			},
			Settings: func() core.Settings { r.mu.Lock(); defer r.mu.Unlock(); return r.set },
			State:    func() core.State { r.mu.Lock(); defer r.mu.Unlock(); return r.state },
			Notice: func(text string) {
				r.mu.Lock()
				r.notices = append(r.notices, text)
				r.mu.Unlock()
				r.bus.Publish(core.Event{Kind: core.EvNotice, Text: text}) // as the controller does
			},
			Changed: func() { r.mu.Lock(); defer r.mu.Unlock(); r.changed++ },
		})
		r.sp.Start(r.bus.Subscribe())
		synctest.Wait()
		fn(r)
		if err := r.sp.Close(); err != nil {
			t.Error(err)
		}
		for k, e := range r.engines {
			if e.Audible() {
				t.Errorf("%s still plays after Close", k)
			}
			if e.Overlapped() {
				t.Errorf("%s played two lines at once", k)
			}
		}
	})
}

func (r *rig) publish(ev core.Event) {
	r.mu.Lock()
	ev.Turn, ev.Conversation = r.turn, "c"
	r.mu.Unlock()
	r.bus.Publish(ev)
	synctest.Wait()
}

func (r *rig) to(s core.State) {
	r.mu.Lock()
	r.state = s
	r.mu.Unlock()
	r.publish(core.Event{Kind: core.EvState, State: s})
}

func (r *rig) newTurn() {
	r.mu.Lock()
	r.turn++
	r.mu.Unlock()
	r.to(core.StateThinking)
}

func (r *rig) step(id, tool, title string) {
	r.to(core.StateActing)
	r.publish(core.Event{Kind: core.EvStepStarted, Step: &core.Step{ID: id, Tool: tool, Title: title, Detail: "SECRET"}})
}

func (r *rig) click(name string) { r.step(name, "click", "Clicking “"+name+"”") }

func (r *rig) settings(mod func(*core.Settings)) {
	r.mu.Lock()
	mod(&r.set)
	r.mu.Unlock()
	r.publish(core.Event{Kind: core.EvSettings})
}

func (r *rig) after(d time.Duration) { time.Sleep(d); synctest.Wait() } // fake time

func (r *rig) said(k core.SpeakEngine) []string {
	var out []string
	for _, u := range r.engines[k].Said() {
		out = append(out, u.Text)
	}
	return out
}

func (r *rig) wantSaid(want ...string) {
	r.t.Helper()
	if got := r.said(core.SpeakSystem); !slices.Equal(got, want) {
		r.t.Errorf("said %q, want %q", got, want)
	}
}

func (r *rig) seen() (notices []string, changed int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.notices), r.changed
}

func TestSpeaksSteps(t *testing.T) {
	set := speakSteps()
	set.SpeakVoiceEN, set.SpeakVoicePT = "en-voice", "pt-voice"
	run(t, set, func(r *rig) {
		r.newTurn()
		r.step("1", "screenshot", "Looking at the screen")
		r.after(2 * time.Second)
		r.step("2", "screenshot", "Looking at the screen")
		r.after(20 * time.Second) // so only the once-per-turn rule can keep it quiet
		r.step("3", "screenshot", "Looking at the screen")
		r.after(2 * time.Second)
		r.click("Send")
		r.after(2 * time.Second)
		r.wantSaid("Looking at the screen", "Clicking “Send”")
		want := speech.Utterance{Text: "Clicking “Send”", Voice: "en-voice", Lang: "en", Speed: 100, Volume: 80}
		if got := r.engines[core.SpeakSystem].Said()[1]; got != want {
			t.Errorf("utterance %+v, want %+v", got, want)
		}
		r.to(core.StateDone)
		r.newTurn()
		r.step("4", "screenshot", "Looking at the screen")
		r.after(time.Second)
		if n := len(r.said(core.SpeakSystem)); n != 3 {
			t.Errorf("said %d lines, want the look again in a new turn", n)
		}
	})
}

func TestOffByDefault(t *testing.T) {
	run(t, core.DefaultSettings(), func(r *rig) {
		r.newTurn()
		r.click("Send")
		r.after(time.Second)
		if len(r.made) != 0 || r.sp.Health(context.Background()) != "" {
			t.Errorf("speech that is off made %v and reports %q", r.made, r.sp.Health(context.Background()))
		}
		// Settings are followed live.
		r.settings(func(s *core.Settings) { *s = speakSteps() })
		r.click("Save")
		r.after(time.Second)
		r.wantSaid("Clicking “Save”")
	})
}

func TestApprovalCutsAStep(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		e := r.engines[core.SpeakSystem]
		e.Length, e.StopTakes = 10*time.Second, 80*time.Millisecond
		r.newTurn()
		r.click("Send")
		r.after(300 * time.Millisecond)
		r.to(core.StateWaiting)
		r.publish(core.Event{Kind: core.EvApprovalRequested, Approval: &core.Approval{ID: "a", Title: "Run this command?", Detail: "SECRET"}})
		r.after(100 * time.Millisecond)
		r.wantSaid("Clicking “Send”", "I need your answer. Run this command?")
		if !e.Audible() {
			t.Error("the end of the step's Stop hit the question")
		}
	})
}

// Every way fazai must fall silent does so at once, and drops the line that waits.
func TestSilence(t *testing.T) {
	for name, stop := range map[string]func(r *rig){
		"listening": func(r *rig) { r.to(core.StateListening) },
		"takeover":  func(r *rig) { r.to(core.StatePaused) },
		"cancel": func(r *rig) {
			r.publish(core.Event{Kind: core.EvTurnDone, Usage: &core.Usage{Cancelled: true}})
		},
		"idle":             func(r *rig) { r.to(core.StateIdle) },
		"new conversation": func(r *rig) { r.publish(core.Event{Kind: core.EvConversationReset}) },
		"speech off":       func(r *rig) { r.settings(func(s *core.Settings) { s.SpeakSteps = false }) },
		"shutdown":         func(r *rig) { _ = r.sp.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			run(t, speakSteps(), func(r *rig) {
				e := r.engines[core.SpeakSystem]
				e.Length = time.Hour
				r.newTurn()
				r.click("One")
				r.after(300 * time.Millisecond)
				r.click("Two")
				if !e.Audible() {
					t.Fatal("nothing plays")
				}
				stop(r)
				synctest.Wait()
				r.after(time.Millisecond)
				if e.Audible() {
					t.Error("still audible")
				}
				r.after(time.Second)
				r.wantSaid("Clicking “One”")
			})
		})
	}
}

func TestQuietReturnsOnlyInSilence(t *testing.T) {
	for _, c := range []struct {
		name  string
		takes time.Duration
		hangs bool
		want  time.Duration
	}{
		{"at once", 0, false, 0},
		{"slow", 80 * time.Millisecond, false, 80 * time.Millisecond},
		{"killed", 0, true, 110 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, speakSteps(), func(r *rig) {
				e := r.engines[core.SpeakSystem]
				e.Length, e.StopTakes, e.StopHangs = time.Hour, c.takes, c.hangs
				r.newTurn()
				r.click("Send")
				r.after(time.Second)
				start := time.Now()
				r.sp.Quiet(context.Background())
				if e.Audible() {
					t.Error("Quiet returned while a line plays")
				}
				if d := time.Since(start); d != c.want {
					t.Errorf("Quiet took %v, want %v", d, c.want)
				}
			})
		})
	}
}

// stuckEngine never stops, not even when its ctx ends.
type stuckEngine struct {
	*fake.Engine
	release chan struct{}
}

func (e stuckEngine) Speak(context.Context, speech.Utterance) error { <-e.release; return nil }
func (e stuckEngine) Stop(context.Context) error                    { <-e.release; return nil }

func TestQuietGivesUpAt150ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := stuckEngine{&fake.Engine{}, make(chan struct{})}
		events := make(chan core.Event)
		sp := speech.New(speech.Options{
			Engine: func(core.SpeakEngine) speech.Engine { return e }, Settings: speakSteps,
			State: func() core.State { return core.StateActing },
		})
		sp.Start(events, func() {})
		events <- core.Event{Kind: core.EvStepStarted, Step: &core.Step{Tool: "click", Title: "Clicking"}}
		time.Sleep(time.Second)
		start := time.Now()
		sp.Quiet(context.Background())
		if d := time.Since(start); d != 150*time.Millisecond {
			t.Errorf("Quiet took %v, want 150 ms", d)
		}
		close(e.release)
		_ = sp.Close()
	})
}

// Events from before Quiet may still arrive after it: they must not end the block.
func TestBlockedUntilListeningEnds(t *testing.T) {
	set := speakSteps()
	set.SpeakReplies = true
	run(t, set, func(r *rig) {
		r.newTurn()
		r.publish(core.Event{Kind: core.EvAssistantMessage, Text: "It is done."})
		// The controller already listens, and Quiet was called, when the old turn's end arrives.
		r.mu.Lock()
		r.state = core.StateListening
		r.mu.Unlock()
		r.sp.Quiet(context.Background())
		r.publish(core.Event{Kind: core.EvState, State: core.StateDone})
		r.publish(core.Event{Kind: core.EvTurnDone, Usage: &core.Usage{}})
		r.click2("Old")
		r.after(time.Second)
		r.wantSaid()

		r.to(core.StateListening)
		r.click2("Listening")
		r.to(core.StateTranscribing)
		r.click2("Transcribing")
		r.after(time.Second)
		r.wantSaid()

		r.newTurn()
		r.click("New")
		r.after(time.Second)
		r.wantSaid("Clicking “New”")
	})
}

// click2 publishes a step without a state, as a late event would.
func (r *rig) click2(name string) {
	r.publish(core.Event{Kind: core.EvStepStarted, Step: &core.Step{ID: name, Tool: "click", Title: "Clicking “" + name + "”"}})
}

// The state alone blocks speech too, whether or not Quiet was called.
func TestListeningStateBlocks(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		for _, st := range []core.State{core.StateListening, core.StateTranscribing, core.StatePaused} {
			r.to(st)
			r.click2(string(st))
			r.after(time.Second)
		}
		r.wantSaid()
	})
}

// lateEngine silences a line at once, but its Stop is at work a little longer.
type lateEngine struct {
	*fake.Engine
	hit chan struct{} // a new line began before Stop returned
}

func (e lateEngine) Stop(ctx context.Context) error {
	err := e.Engine.Stop(ctx)
	time.Sleep(90 * time.Millisecond)
	if e.Audible() {
		close(e.hit)
	}
	return err
}

func TestNextLineWaitsForStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := lateEngine{&fake.Engine{Length: 10 * time.Second}, make(chan struct{})}
		events := make(chan core.Event)
		sp := speech.New(speech.Options{
			Engine: func(core.SpeakEngine) speech.Engine { return e }, Settings: speakSteps,
			State: func() core.State { return core.StateActing },
		})
		sp.Start(events, func() {})
		events <- core.Event{Kind: core.EvStepStarted, Step: &core.Step{Tool: "click", Title: "Clicking"}}
		time.Sleep(time.Second)
		events <- core.Event{Kind: core.EvApprovalRequested, Approval: &core.Approval{ID: "a"}}
		time.Sleep(time.Second)
		select {
		case <-e.hit:
			t.Error("the question began while the engine was still stopping")
		default:
		}
		if n := len(e.Said()); n != 2 {
			t.Errorf("said %d lines, want 2", n)
		}
		if err := sp.Close(); err != nil {
			t.Error(err)
		}
	})
}

// When Hex can't start, the turn ends in an error and speech comes back.
func TestUnblockedAfterVoiceFailed(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		r.to(core.StateListening)
		r.sp.Quiet(context.Background())
		r.to(core.StateError)
		r.newTurn()
		r.click("Send")
		r.after(time.Second)
		r.wantSaid("Clicking “Send”")
	})
}

func TestReplies(t *testing.T) {
	set := core.DefaultSettings()
	set.SpeakReplies, set.SpeakEngine, set.SpeakVoicePT = true, core.SpeakSystem, "Letícia"
	run(t, set, func(r *rig) {
		say := func(msgs ...string) {
			r.newTurn()
			for i, m := range msgs {
				if i > 0 {
					r.click(fmt.Sprint(i))
				}
				r.publish(core.Event{Kind: core.EvAssistantMessage, Text: m})
			}
			r.publish(core.Event{Kind: core.EvTurnDone, Usage: &core.Usage{}})
			r.to(core.StateDone)
			r.after(2 * time.Second)
		}
		say("I will open it.", "It is open now. Anything else?")
		say("Abri a agenda. Mais?")
		say("Das Fenster ist offen.")
		r.wantSaid("It is open now.", "Abri a agenda.")
		if u := r.engines[core.SpeakSystem].Said()[1]; u.Lang != "pt" || u.Voice != "Letícia" {
			t.Errorf("the Portuguese reply was spoken as %+v", u)
		}
	})
}

// A crash restarts the same engine once per turn. After the second, fazai says so once per run and
// never turns to the other engine.
func TestFailureNoticeOnceAndNoSwap(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		e := r.engines[core.SpeakSystem]
		e.Fail = func(int, speech.Utterance) error { return errors.New("crashed") }
		for turn := range 3 {
			r.newTurn()
			for i := range 4 {
				r.click(fmt.Sprintf("b%d%d", turn, i))
				r.after(time.Second)
			}
		}
		if got := r.said(core.SpeakSystem); len(got) != 6 || got[0] != got[1] {
			t.Errorf("tried %q, want each turn's first line twice", got)
		}
		notices, changed := r.seen()
		want := "Speech is off for now: the voice engine stopped working. Choose another in Settings"
		if !slices.Equal(notices, []string{want}) {
			t.Errorf("notices %q, want one", notices)
		}
		if got := r.sp.Health(context.Background()); got != want || changed != 1 {
			t.Errorf("health %q after %d changes", got, changed)
		}
		if slices.Contains(r.made, core.SpeakLocal) {
			t.Error("another engine took over")
		}
	})
}

func TestRecoversAfterOneCrash(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		r.engines[core.SpeakSystem].Fail = func(n int, _ speech.Utterance) error {
			if n == 1 {
				return errors.New("crashed")
			}
			return nil
		}
		r.newTurn()
		r.click("Send")
		r.after(2 * time.Second)
		r.wantSaid("Clicking “Send”", "Clicking “Send”")
		if n, _ := r.seen(); len(n) != 0 {
			t.Errorf("notices %q for a crash the restart fixed", n)
		}
	})
}

func TestHealthRecovers(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		r.engines[core.SpeakSystem].Fail = func(n int, _ speech.Utterance) error {
			if n <= 2 {
				return errors.New("crashed")
			}
			return nil
		}
		for i := range 2 {
			r.newTurn()
			r.click(fmt.Sprint(i))
			r.after(2 * time.Second)
		}
		if _, changed := r.seen(); changed != 2 || r.sp.Health(context.Background()) != "" {
			t.Errorf("health %q after %d changes, want it to clear once a line was spoken", r.sp.Health(context.Background()), changed)
		}
	})
}

func TestEngineNotReady(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		e := r.engines[core.SpeakSystem]
		e.SetStatus(errors.New("the voice “Luciana” isn't installed."))
		r.newTurn()
		r.click("One")
		r.after(time.Second)
		r.newTurn()
		r.click("Two")
		r.after(time.Second)
		r.wantSaid()
		want := "Speech is off for now: the voice “Luciana” isn't installed. Choose another in Settings"
		if n, _ := r.seen(); !slices.Equal(n, []string{want}) {
			t.Errorf("notices %q", n)
		}
		e.SetStatus(nil)
		if h := r.sp.Health(context.Background()); h != "" { // Recheck, after the user installed it
			t.Errorf("health %q", h)
		}
		r.click("Three")
		r.after(time.Second)
		r.wantSaid("Clicking “Three”")
	})
}

func TestNoEngine(t *testing.T) {
	for name, c := range map[string]struct {
		kind    core.SpeakEngine
		health  string
		notices int
	}{
		"not chosen":        {core.SpeakNone, "no voice engine is chosen. Choose one in Settings", 0},
		"not in this build": {core.SpeakLocal, "isn't available in this build", 1},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, core.DefaultSettings(), func(r *rig) {
				r.engines = map[core.SpeakEngine]*fake.Engine{core.SpeakSystem: {}}
				r.settings(func(s *core.Settings) { s.SpeakSteps, s.SpeakEngine = true, c.kind })
				r.newTurn()
				r.click("One")
				r.after(time.Second)
				r.click("Two")
				r.after(time.Second)
				r.wantSaid()
				n, changed := r.seen()
				if h := r.sp.Health(context.Background()); !strings.Contains(h, c.health) || len(n) != c.notices || changed != 1 {
					t.Errorf("health %q, notices %q, %d changes", h, n, changed)
				}
			})
		})
	}
}

func TestSkipsWithoutVoice(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		r.engines[core.SpeakSystem].Fail = func(int, speech.Utterance) error { return speech.ErrNoVoice }
		r.newTurn()
		r.click("One")
		r.after(time.Second)
		r.click("Two")
		r.after(time.Second)
		r.wantSaid("Clicking “One”", "Clicking “Two”")
		if n, _ := r.seen(); len(n) != 0 {
			t.Errorf("notices %q for a language without a voice", n)
		}
	})
}

func TestChangingEngineClosesTheOld(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		r.engines[core.SpeakSystem].Length = time.Hour
		r.newTurn()
		r.click("One")
		r.after(time.Second)
		r.settings(func(s *core.Settings) { s.SpeakEngine = core.SpeakLocal })
		r.after(time.Second)
		if _, _, closes := r.engines[core.SpeakSystem].Calls(); closes != 1 || r.engines[core.SpeakSystem].Audible() {
			t.Errorf("the old engine was closed %d times, audible %v", closes, r.engines[core.SpeakSystem].Audible())
		}
		r.click("Two")
		r.after(time.Second)
		if got := r.said(core.SpeakLocal); !slices.Equal(got, []string{"Clicking “Two”"}) {
			t.Errorf("the new engine said %q", got)
		}
	})
}

func TestRestsAfterTheTurn(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		rests := func() int { _, n, _ := r.engines[core.SpeakSystem].Calls(); return n }
		r.newTurn()
		r.click("One")
		r.after(time.Minute)
		if rests() != 0 {
			t.Fatal("rested during a turn")
		}
		r.to(core.StateDone)
		r.after(20 * time.Second)
		r.newTurn() // a follow-up starts the wait again
		r.to(core.StateDone)
		r.after(29 * time.Second)
		if rests() != 0 {
			t.Fatal("rested too early")
		}
		r.after(time.Second)
		if rests() != 1 {
			t.Fatalf("rested %d times after 30 s", rests())
		}
		r.after(time.Hour)
		if rests() != 1 {
			t.Error("rested again with nothing loaded")
		}
	})
}

// Quiet, events, settings and Close from everywhere at once, for the race detector.
func TestConcurrentUse(t *testing.T) {
	run(t, speakSteps(), func(r *rig) {
		r.newTurn()
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				for j := range 50 {
					switch i {
					case 0:
						r.sp.Quiet(context.Background())
					case 1:
						r.bus.Publish(core.Event{Kind: core.EvStepStarted, Step: &core.Step{ID: fmt.Sprint(j), Tool: "click", Title: fmt.Sprint("Clicking “", j, "”")}})
						r.bus.Publish(core.Event{Kind: core.EvState, State: core.StateActing})
					case 2:
						r.mu.Lock()
						r.set.SpeakEngine = []core.SpeakEngine{core.SpeakSystem, core.SpeakLocal, core.SpeakNone}[j%3]
						r.mu.Unlock()
						r.bus.Publish(core.Event{Kind: core.EvSettings})
					case 3:
						r.sp.Health(context.Background())
					}
					time.Sleep(time.Duration(j%7) * 60 * time.Millisecond)
				}
			})
		}
		wg.Wait()
	})
}
