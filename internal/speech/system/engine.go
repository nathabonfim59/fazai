// Package system speaks with the operating system's own voices: speech-dispatcher on Linux, SAPI 5
// on Windows and AVSpeechSynthesizer on macOS. The system plays the sound; fazai handles no audio.
//
// Any program can add a voice to a system, and some of those send the text to a server. So each
// player lists only voices it can tell are the system's own, checks that again before every line,
// and counts the others as hidden. Only English and Portuguese voices are looked at, the languages
// fazai speaks.
package system

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// player is one system's voices. speak is called for one line at a time, and rest only between
// lines; status and voices may come at any time.
type player interface {
	status(ctx context.Context) error
	voices(ctx context.Context) ([]candidate, int, error)
	// speak plays u, whose text is clean and never empty. When stop ends it silences the line,
	// waits until that is certain and returns speech.ErrStopped, or errUnsure when it can't tell.
	// When kill ends, always after stop, it returns at once.
	speak(stop, kill context.Context, u speech.Utterance) error
	rest()
}

// errUnsure is a line that was told to stop without a sign that it did.
var errUnsure = errors.New("the system voice didn't confirm that it stopped")

var errClosed = errors.New("the system voice is closed")

// abandonGrace bounds the wait for a player that was told to let go. It should take no time.
const abandonGrace = 100 * time.Millisecond

type engine struct {
	p    player
	turn chan struct{} // holds one token while a Speak runs

	mu     sync.Mutex
	run    *run // the line that plays, or nil
	rested bool // Rest came while run played
	closed bool
}

// run is one Speak.
type run struct {
	stop, kill context.CancelFunc
	done       chan struct{}
	unsure     bool // set before done closes
}

// New returns the engine for this system's voices. It starts nothing.
func New() speech.Engine { return newEngine(newPlayer()) }

func newEngine(p player) *engine { return &engine{p: p, turn: make(chan struct{}, 1)} }

func (e *engine) Status(ctx context.Context) error { return e.p.status(ctx) }

func (e *engine) Voices(ctx context.Context) ([]speech.Voice, int, error) {
	cs, hidden, err := e.p.voices(ctx)
	if err != nil {
		return nil, 0, err
	}
	return listed(cs), hidden, nil
}

func (e *engine) Speak(ctx context.Context, u speech.Utterance) error {
	u.Text = plainText(u.Text)
	select {
	case e.turn <- struct{}{}:
		defer func() { <-e.turn }()
	case <-ctx.Done():
		return speech.ErrStopped
	}
	if ctx.Err() != nil {
		return speech.ErrStopped
	}
	stop, cancelStop := context.WithCancel(ctx)
	defer cancelStop()
	// A line whose own ctx ends is still silenced in good order, so kill doesn't follow ctx.
	kill, cancelKill := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelKill()
	r := &run{stop: cancelStop, kill: cancelKill, done: make(chan struct{})}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errClosed
	}
	e.run, e.rested = r, false
	e.mu.Unlock()

	var err error
	if u.Text != "" {
		err = e.p.speak(stop, kill, u)
	}

	e.mu.Lock()
	r.unsure = errors.Is(err, errUnsure)
	e.run = nil
	if e.rested {
		e.p.rest()
	}
	e.mu.Unlock()
	close(r.done)
	if stop.Err() != nil {
		return speech.ErrStopped
	}
	return err
}

func (e *engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	r := e.run
	e.mu.Unlock()
	if r == nil {
		return nil
	}
	r.stop()
	select {
	case <-r.done:
	case <-ctx.Done():
		r.kill()
		select {
		case <-r.done:
		case <-time.After(abandonGrace):
			return fmt.Errorf("%w: %w", errUnsure, ctx.Err())
		}
	}
	if r.unsure {
		return errUnsure
	}
	return nil
}

func (e *engine) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run != nil {
		e.rested = true
		return
	}
	e.p.rest()
}

func (e *engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := e.Stop(ctx)
	e.Rest()
	return err
}
