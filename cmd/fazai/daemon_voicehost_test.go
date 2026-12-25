package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/fake"
	uivoice "github.com/nathabonfim59/fazai/internal/ui/voice"
)

func testLine() uivoice.Line {
	return uivoice.Line{Engine: core.SpeakSystem, Text: "Hello", Lang: uivoice.English, Voice: "v1", Speed: 120, Volume: 50}
}

// A test in the settings is as silent for the microphone as everything else fazai says, also
// while speech itself is off.
func TestVoiceTestStopsForTheMicrophone(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	e := &fake.Engine{Length: time.Hour, StopTakes: 40 * time.Millisecond, Started: make(chan speech.Utterance, 4)}
	audible := make(chan bool, 1)
	release := make(chan struct{})
	m := newM2(t, m2Opts{tune: func(d *coreDeps) {
		d.Speech = func(core.SpeakEngine) speech.Engine { return e }
		d.Voice = func(ctx context.Context, _ string) (orchestrator.Dictation, error) {
			audible <- e.Audible()
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil, errors.New("no Hex")
		}
	}}, nil)
	done := make(chan error, 1)
	go func() { done <- m.core.voices.Test(t.Context(), testLine()) }()
	select {
	case u := <-e.Started:
		if u != (speech.Utterance{Text: "Hello", Lang: "en", Voice: "v1", Speed: 120, Volume: 50}) {
			t.Errorf("spoke %+v", u)
		}
	case <-time.After(waitFor):
		t.Fatal("the test said nothing")
	}
	if err := m.core.voices.Test(t.Context(), testLine()); !errors.Is(err, errTestRunning) {
		t.Errorf("a second test: %v", err)
	}
	m.ctl.Listen()
	select {
	case a := <-audible:
		if a {
			t.Error("Hex started recording while the test spoke")
		}
	case <-time.After(waitFor):
		t.Fatal("Hex was never started")
	}
	if err := <-done; err != nil {
		t.Errorf("a test the microphone ended: %v", err)
	}
	// Nor does one begin now.
	if err := m.core.voices.Test(t.Context(), testLine()); !errors.Is(err, errTestListening) {
		t.Errorf("a test while listening: %v", err)
	}
	if n := len(e.Said()); n != 1 {
		t.Errorf("%d lines were spoken", n)
	}
	close(release)
}

func TestVoiceHost(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	e := &fake.Engine{Length: time.Hour, Known: []speech.Voice{{ID: "a", Name: "Ana", Lang: "pt-BR"}}, Started: make(chan speech.Utterance, 4)}
	h := newVoiceHost(func(k core.SpeakEngine) speech.Engine {
		if k == core.SpeakSystem {
			return e
		}
		return newSpeechEngine(k)
	}, nil)
	changed := 0
	h.state, h.changed = func() core.State { return core.StateIdle }, func() { changed++ }
	ctx := t.Context()
	if m := h.Model(); m.Size < 60<<20 || m.Licence == "" || m.Name == "" || m.Source != "huggingface.co" {
		t.Errorf("Model() = %+v", m)
	}
	if h.model.Path() == "" || filepath.Dir(h.model.Path()) != filepath.Join(dir, "fazai", "voices") {
		t.Errorf("the model is kept in %q", h.model.Path())
	}
	if h.Downloaded(ctx) {
		t.Error("a missing model is downloaded")
	}
	if vs, _, err := h.Voices(ctx, core.SpeakSystem); err != nil || len(vs) != 1 || vs[0] != (uivoice.Voice{ID: "a", Name: "Ana", Lang: "pt-BR"}) {
		t.Errorf("Voices = %+v, %v", vs, err)
	}
	if err := h.Status(ctx, core.SpeakNone); err == nil {
		t.Error("no engine can speak")
	}
	// The user leaves the page: silence, and no error to show.
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- h.Test(ctx, testLine()) }()
	<-e.Started
	cancel()
	if err := <-done; err != nil || e.Audible() {
		t.Errorf("cancelled test: %v, audible %v", err, e.Audible())
	}
	if err := h.Remove(t.Context()); err != nil || changed != 1 {
		t.Errorf("Remove: %v, %d checks", err, changed)
	}
}
