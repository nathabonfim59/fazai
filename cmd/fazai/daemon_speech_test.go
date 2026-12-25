package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/health"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/fake"
)

// askingEngine asks the controller something before it stops, which would hang if fazai waited for
// silence with the controller locked.
type askingEngine struct {
	*fake.Engine
	ctl atomic.Pointer[orchestrator.Controller]
}

func (e *askingEngine) Stop(ctx context.Context) error {
	if c := e.ctl.Load(); c != nil {
		c.Status()
	}
	return e.Engine.Stop(ctx)
}

func speechSettings() *core.Settings {
	set := core.DefaultSettings()
	set.SpeakSteps, set.SpeakReplies, set.SpeakEngine = true, true, core.SpeakSystem
	return &set
}

// speechM2 is a daemon whose turns ask to run a command and whose voice is e.
func speechM2(t *testing.T, e speech.Engine, tune func(*coreDeps)) *m2 {
	return newM2(t, m2Opts{settings: speechSettings(), tune: func(d *coreDeps) {
		d.Speech = func(k core.SpeakEngine) speech.Engine {
			if k != core.SpeakSystem {
				t.Errorf("engine %q was asked for", k)
			}
			return e
		}
		if tune != nil {
			tune(d)
		}
	}}, func(ctx context.Context, call callFn) { call(ctx, "run_command", `{"command":"echo SECRET"}`) })
}

func heard(t *testing.T, e *fake.Engine) string {
	t.Helper()
	select {
	case u := <-e.Started:
		return u.Text
	case <-time.After(waitFor):
		t.Fatal("nothing was spoken")
		return ""
	}
}

// Hex starts recording only once fazai's voice can't be heard any more.
func TestVoiceStartsInSilence(t *testing.T) {
	e := &askingEngine{Engine: &fake.Engine{Length: time.Hour, StopTakes: 50 * time.Millisecond, Started: make(chan speech.Utterance, 16)}}
	audible := make(chan bool, 1)
	m := speechM2(t, e, func(d *coreDeps) {
		start := d.Voice
		d.Voice = func(ctx context.Context, lang string) (orchestrator.Dictation, error) {
			audible <- e.Audible()
			return start(ctx, lang)
		}
	})
	e.ctl.Store(m.core.ctl)
	c := m.subscribe()
	m.ctl.Submit("do it")
	c.untilKind(core.EvApprovalRequested)
	if got := heard(t, e.Engine); got != "I need your answer. Run this command?" {
		t.Errorf("said %q", got)
	}
	m.ctl.Cancel()
	c.untilState(core.StateIdle)
	// Speaks again in the next turn, and is cut by the microphone rather than by an event: the
	// controller allows Listen only outside a turn, so the line is the end of a failed one.
	m.claude.script = func(context.Context, *fakeSession, string, func(agent.Event)) error { return errors.New("broken") }
	m.ctl.Submit("again")
	c.untilState(core.StateError)
	if got := heard(t, e.Engine); got != "Something went wrong" {
		t.Errorf("said %q", got)
	}
	m.ctl.Listen()
	select {
	case a := <-audible:
		if a {
			t.Error("Hex started recording while fazai spoke")
		}
	case <-time.After(waitFor):
		t.Fatal("Hex was never started")
	}
	for _, u := range e.Said() {
		if strings.Contains(u.Text, "SECRET") {
			t.Errorf("said a command: %q", u.Text)
		}
	}
}

// Speech comes back after a dictation that couldn't start.
func TestSpeaksAgainAfterHexFailed(t *testing.T) {
	e := &fake.Engine{Length: time.Millisecond, Started: make(chan speech.Utterance, 16)}
	m := speechM2(t, e, func(d *coreDeps) {
		d.Voice = func(context.Context, string) (orchestrator.Dictation, error) { return nil, errors.New("no Hex") }
	})
	c := m.subscribe()
	m.ctl.Listen()
	c.untilState(core.StateError)
	m.ctl.Submit("do it")
	if got := heard(t, e); got != "I need your answer. Run this command?" {
		t.Errorf("said %q", got)
	}
}

func TestQuietVoiceSkipsCancelledDictation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := quietVoice(speech.New(speech.Options{}), nil, func(context.Context, string) (orchestrator.Dictation, error) {
		t.Error("Hex was started for a cancelled dictation")
		return nil, nil
	})
	if _, err := start(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if quietVoice(nil, nil, nil) != nil {
		t.Error("a missing VoiceStarter was hidden from the controller")
	}
}

// Health says why speech is silent, live, and shows no notice when no engine was chosen.
func TestSpeechHealth(t *testing.T) {
	m := newM2(t, m2Opts{tune: func(d *coreDeps) {
		d.Speech = func(core.SpeakEngine) speech.Engine { return nil }
		d.CheckHealth = func(context.Context, core.AgentKind) health.Report { return health.Report{} }
	}}, nil)
	c := m.subscribe()
	set := m.ctl.Settings()
	set.SpeakSteps = true
	if err := m.ctl.UpdateSettings(set); err != nil {
		t.Fatal(err)
	}
	speechIs := func(want string) {
		t.Helper()
		c.until("health "+want, func(ev core.Event) bool {
			return ev.Kind == core.EvHealth && (want == "" && ev.Health.Speech == "" || want != "" && strings.Contains(ev.Health.Speech, want))
		})
	}
	speechIs("no voice engine is chosen")
	set.SpeakEngine = core.SpeakLocal
	if err := m.ctl.UpdateSettings(set); err != nil {
		t.Fatal(err)
	}
	speechIs("isn't available in this build")
	set.SpeakSteps = false
	if err := m.ctl.UpdateSettings(set); err != nil {
		t.Fatal(err)
	}
	speechIs("")
	if slices.ContainsFunc(c.seen, func(ev core.Event) bool { return ev.Kind == core.EvNotice }) {
		t.Error("a notice was shown before anything was to be spoken")
	}
}
