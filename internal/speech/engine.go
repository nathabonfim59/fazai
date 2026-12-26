// Package speech reads the capsule's steps, and the start of the answer, aloud. It is off by
// default and works on this computer only: no engine may send text anywhere. The engines are in
// its sub-packages: local (a small model) and system (the operating system's voices).
package speech

import (
	"context"
	"errors"
)

// Engine turns text into sound on the default output. The Speaker makes one Speak at a time;
// every other method may be called at any time, from any goroutine.
type Engine interface {
	// Status is nil when the engine can speak now, else why not, in words for the user ("the voice
	// model isn't downloaded"). It must be quick and must not start anything that stays.
	Status(ctx context.Context) error
	// Voices lists the voices that are known to work offline. A voice the engine can't be sure
	// about is left out and counted in hidden.
	Voices(ctx context.Context) (voices []Voice, hidden int, err error)
	// Speak plays u and returns when it ended: nil when it was played whole, ErrStopped after Stop
	// or when ctx ends. It starts the engine when needed.
	Speak(ctx context.Context, u Utterance) error
	// Stop ends what is playing, and returns only once nothing can be heard any more. When ctx ends
	// first it kills what plays instead of waiting on. With nothing playing it returns at once.
	Stop(ctx context.Context) error
	// Rest gives back memory and processes until the next Speak.
	Rest()
	Close() error
}

// Voice is one voice of an engine.
type Voice struct {
	ID   string // what Settings keeps; stable between runs
	Name string // for people
	Lang string // BCP 47, such as "en-US" or "pt-BR"
}

// Utterance is one line to speak.
type Utterance struct {
	Text   string // plain text of one line, already free of anything private
	Voice  string // a Voice.ID, or "" for the engine's default voice of Lang
	Lang   string // "en" or "pt"
	Speed  int    // percent, 50 to 200
	Volume int    // percent, 1 to 100
}

var (
	// ErrStopped is what Speak returns when it was stopped. It is not a failure.
	ErrStopped = errors.New("speech was stopped")
	// ErrNoVoice says the engine has no voice for the language. The line is skipped, silently.
	ErrNoVoice = errors.New("there is no voice for this language")
)
