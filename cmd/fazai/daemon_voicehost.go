package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/local"
	uivoice "github.com/nathabonfim59/fazai/internal/ui/voice"
)

const (
	// testStop is how long a test's engine has to stop by itself before it kills what plays, and
	// testQuiet how long the microphone waits for it, both as for the Speaker.
	testStop  = 110 * time.Millisecond
	testQuiet = 150 * time.Millisecond
)

var (
	errTestListening = errors.New("fazai is listening, so the voice stays quiet")
	errTestRunning   = errors.New("another test is still playing")
)

// voiceHost lets the settings list, try and download voices. A test has an engine of its own, so
// the draft it tries changes nothing of what fazai uses.
type voiceHost struct {
	engines  speechEngines
	model    *local.Model // nil when there is no folder for it; modelErr says why
	modelErr error
	state    func() core.State
	changed  func() // the setup checks have to look again

	mu  sync.Mutex
	cur *voiceTest
}

type voiceTest struct {
	cancel context.CancelFunc
	done   chan struct{} // closed once nothing of the test can be heard
}

func newVoiceHost(engines speechEngines, ctl *atomic.Pointer[orchestrator.Controller]) *voiceHost {
	if engines == nil {
		return nil
	}
	h := &voiceHost{
		engines: engines,
		state:   func() core.State { return ctl.Load().Status().State },
		changed: func() { ctl.Load().Recheck() },
	}
	h.model, h.modelErr = local.NewModel("")
	return h
}

func (h *voiceHost) Model() uivoice.Model {
	m := uivoice.Model{Name: local.ModelName, Source: local.ModelSource}
	if h.model != nil {
		m.Licence, m.Size = h.model.Licence(), h.model.Size()
	}
	return m
}

// use runs fn with an engine of its own.
func (h *voiceHost) use(kind core.SpeakEngine, fn func(speech.Engine) error) error {
	eng := h.engines(kind)
	if eng == nil {
		return errors.New("this voice engine isn't available in this build")
	}
	defer func() {
		if err := eng.Close(); err != nil {
			slog.Warn("speech: closing the settings' voice engine", "err", err)
		}
	}()
	return fn(eng)
}

func (h *voiceHost) Status(ctx context.Context, kind core.SpeakEngine) error {
	return h.use(kind, func(e speech.Engine) error {
		err := e.Status(ctx)
		if errors.Is(err, local.ErrNotDownloaded) {
			return fmt.Errorf("%w", uivoice.ErrNotDownloaded)
		}
		return err
	})
}

func (h *voiceHost) Voices(ctx context.Context, kind core.SpeakEngine) (out []uivoice.Voice, hidden int, err error) {
	err = h.use(kind, func(e speech.Engine) error {
		vs, n, err := e.Voices(ctx)
		for _, v := range vs {
			out = append(out, uivoice.Voice{ID: v.ID, Name: v.Name, Lang: v.Lang})
		}
		hidden = n
		return err
	})
	return out, hidden, err
}

func (h *voiceHost) Test(ctx context.Context, l uivoice.Line) error {
	return h.use(l.Engine, func(eng speech.Engine) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		t := &voiceTest{cancel: cancel, done: make(chan struct{})}
		h.mu.Lock()
		if h.cur != nil {
			h.mu.Unlock()
			return errTestRunning
		}
		h.cur = t
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			h.cur = nil
			h.mu.Unlock()
			close(t.done)
		}()
		// Only now: a dictation that begins later finds the test and stops it (see quiet).
		if s := h.state(); s == core.StateListening || s == core.StateTranscribing {
			return errTestListening
		}
		// Whatever ends the test silences the engine too, and Test returns only after that.
		silent := make(chan struct{})
		calledOff := context.AfterFunc(ctx, func() {
			defer close(silent)
			stop, cancel := context.WithTimeout(context.Background(), testStop)
			defer cancel()
			if err := eng.Stop(stop); err != nil {
				slog.Warn("speech: stopping a voice test", "err", err)
			}
		})
		defer func() {
			if !calledOff() {
				<-silent
			}
		}()
		err := eng.Speak(ctx, speech.Utterance{Text: l.Text, Lang: l.Lang, Voice: l.Voice, Speed: l.Speed, Volume: l.Volume})
		switch {
		case ctx.Err() != nil, errors.Is(err, speech.ErrStopped):
			return nil // the user, or the microphone, ended it: nothing went wrong
		case errors.Is(err, speech.ErrNoVoice):
			return errors.New("this voice engine has no voice for this language")
		case errors.Is(err, local.ErrNotDownloaded):
			return fmt.Errorf("%w", uivoice.ErrNotDownloaded)
		}
		return err
	})
}

// quiet ends a test before the microphone opens.
func (h *voiceHost) quiet(ctx context.Context) {
	h.mu.Lock()
	t := h.cur
	h.mu.Unlock()
	if t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, testQuiet)
	defer cancel()
	t.cancel()
	select {
	case <-t.done:
	case <-ctx.Done():
	}
}

func (h *voiceHost) Downloaded(context.Context) bool {
	return h.model != nil && h.model.Status() == nil
}

func (h *voiceHost) Download(ctx context.Context, progress func(done, total int64)) error {
	if h.model == nil {
		return h.modelErr
	}
	defer h.changed()
	return h.model.Download(ctx, progress)
}

func (h *voiceHost) Remove(context.Context) error {
	if h.model == nil {
		return h.modelErr
	}
	defer h.changed()
	return h.model.Remove()
}

// showVoice gives the UI the voices for its settings, when both have them. Call it before Run.
func showVoice(ui uiPart, c corePart) {
	u, ok := ui.(interface{ SetVoice(uivoice.Host) })
	if !ok {
		return
	}
	if d, ok := c.(*daemonCore); ok && d.voices != nil {
		u.SetVoice(d.voices)
	}
}
