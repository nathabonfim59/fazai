package main

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/health"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/local"
	"github.com/nathabonfim59/fazai/internal/speech/system"
)

// speechEngines makes the voice engine of a kind, or nil when this build doesn't have it.
type speechEngines func(core.SpeakEngine) speech.Engine

// newSpeechEngine is the daemon's speechEngines: one case per engine. It must not block or start
// anything, and must return a plain nil, not a nil pointer in the interface.
func newSpeechEngine(kind core.SpeakEngine) speech.Engine {
	switch kind {
	case core.SpeakLocal:
		return local.New("", "")
	case core.SpeakSystem:
		return system.New()
	}
	return nil // Settings and the capsule then say it isn't available in this build
}

// newSpeaker builds the Speaker for a controller that doesn't exist yet: ctl is filled in before
// it starts. nil without engines.
func newSpeaker(engines speechEngines, ctl *atomic.Pointer[orchestrator.Controller]) *speech.Speaker {
	if engines == nil {
		return nil
	}
	return speech.New(speech.Options{
		Engine:   engines,
		Settings: func() core.Settings { return ctl.Load().Settings() },
		State:    func() core.State { return ctl.Load().Status().State },
		Notice:   func(text string) { ctl.Load().Notice(text) },
		Changed:  func() { ctl.Load().Recheck() },
	})
}

// quietVoice makes every dictation wait until fazai is silent, so Hex never hears its voice. The
// controller calls a VoiceStarter on a worker and without its lock, so nothing else waits.
func quietVoice(s *speech.Speaker, h *voiceHost, start orchestrator.VoiceStarter) orchestrator.VoiceStarter {
	if s == nil || start == nil {
		return start
	}
	return func(ctx context.Context, language string) (orchestrator.Dictation, error) {
		// Both at once: each may take most of what the user can wait.
		var wg sync.WaitGroup
		if h != nil {
			wg.Go(func() { h.quiet(ctx) })
		}
		s.Quiet(ctx)
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err // cancelled while waiting, maybe before it was silent
		}
		return start(ctx, language)
	}
}

// speechHealth adds what the Speaker knows to the setup probes.
func speechHealth(s *speech.Speaker, check func(context.Context, core.AgentKind) health.Report) func(context.Context, core.AgentKind) health.Report {
	if s == nil || check == nil {
		return check
	}
	return func(ctx context.Context, kind core.AgentKind) health.Report {
		return check(ctx, kind).With(health.SpeechResult(s.Health(ctx)))
	}
}
