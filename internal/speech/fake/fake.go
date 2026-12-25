// Package fake is a voice engine without sound, for tests.
package fake

import (
	"context"
	"sync"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// Engine pretends to speak: a line can be "heard" from Speak until it ends or is stopped. Set the
// exported fields before the engine is used.
type Engine struct {
	Length    time.Duration // how long a line plays; 1 s by default
	StopTakes time.Duration // how long Stop needs to silence it
	StopHangs bool          // Stop never silences it by itself: only the end of its ctx does, as a kill
	Known     []speech.Voice
	// Fail, when set, may fail the nth Speak (from 1).
	Fail func(n int, u speech.Utterance) error
	// Started gets every line as it begins, when set. It must have room.
	Started chan speech.Utterance

	mu      sync.Mutex
	status  error
	said    []speech.Utterance
	stop    chan struct{} // of the line playing; nil when silent
	overlap bool
	stops   int
	rests   int
	closed  int
}

var _ speech.Engine = (*Engine)(nil)

// SetStatus changes what Status answers.
func (e *Engine) SetStatus(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status = err
}

func (e *Engine) Status(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

func (e *Engine) Voices(context.Context) ([]speech.Voice, int, error) { return e.Known, 0, nil }

func (e *Engine) Speak(ctx context.Context, u speech.Utterance) error {
	e.mu.Lock()
	if ctx.Err() != nil { // with the lock, so a Stop after the end of ctx finds the line or prevents it
		e.mu.Unlock()
		return speech.ErrStopped
	}
	e.said = append(e.said, u)
	n := len(e.said)
	if e.Fail != nil {
		if err := e.Fail(n, u); err != nil {
			e.mu.Unlock()
			return err
		}
	}
	e.overlap = e.overlap || e.stop != nil
	stop := make(chan struct{})
	e.stop = stop
	e.mu.Unlock()
	if e.Started != nil {
		e.Started <- u
	}
	length := e.Length
	if length == 0 {
		length = time.Second
	}
	t := time.NewTimer(length)
	defer t.Stop()
	select {
	case <-t.C:
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.stop == stop {
			e.stop = nil
		}
		return nil
	case <-stop: // the end of ctx alone doesn't silence it, so a missing Stop shows in tests
		return speech.ErrStopped
	}
}

func (e *Engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	e.stops++
	stop := e.stop
	e.mu.Unlock()
	if stop == nil {
		return nil
	}
	var timer <-chan time.Time
	if !e.StopHangs {
		t := time.NewTimer(e.StopTakes)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-timer:
	case <-ctx.Done():
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stop == stop {
		close(stop)
		e.stop = nil
	}
	return nil
}

func (e *Engine) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rests++
}

func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed++
	return nil
}

// Audible reports whether a line can be heard now.
func (e *Engine) Audible() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stop != nil
}

// Said returns every line given to Speak, failed ones too.
func (e *Engine) Said() []speech.Utterance {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]speech.Utterance(nil), e.said...)
}

// Overlapped reports whether two lines ever played at once.
func (e *Engine) Overlapped() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.overlap
}

// Calls counts Stop, Rest and Close.
func (e *Engine) Calls() (stops, rests, closes int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stops, e.rests, e.closed
}
