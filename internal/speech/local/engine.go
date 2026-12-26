// Package local speaks with a small model on this computer. The model runs in fazai-voice, a
// program of its own (voice/ in this repository) that has no network code; this package starts
// it when there is something to say, and downloads the model when the user asks for it.
package local

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/cpu"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// voiceID is the model's only voice.
const voiceID = "phonon-en"

const (
	// maxText is far more than a line of the capsule, and little enough for the helper's input.
	maxText = 1000
	// Loading takes well under a second, but a cold and busy disk can need much longer.
	readyLimit = 20 * time.Second
	// The model makes the first sound in about 100 ms.
	startLimit = 10 * time.Second
	// How long a line may stay audible after its context ended, before the helper is killed.
	cancelGrace = 300 * time.Millisecond
	// A killed process is gone at once, unless the system itself hangs.
	killLimit = 2 * time.Second
)

var errClosed = errors.New("the voice engine is closed")

type engine struct {
	helper string
	model  *Model
	args   []string
	// Shorter in tests.
	readyLimit, startLimit time.Duration

	mu     sync.Mutex
	proc   *process // nil until the first line, and after Rest
	cur    *job
	lastID uint64
	rests  int // counts Rest and Close, so that a helper started meanwhile isn't kept
	closed bool
	procs  sync.WaitGroup
}

// New returns the engine. helper is the path of fazai-voice; "" looks for it beside the fazai
// program, then in ../lib/fazai, then in PATH. dir is the voices folder; "" is DefaultDir. It
// starts nothing.
func New(helper, dir string) speech.Engine { return newEngine(helper, dir) }

// NewWAV returns an engine that plays nothing: each line it speaks replaces the sound file.
func NewWAV(helper, dir, file string) speech.Engine {
	e := newEngine(helper, dir)
	e.args = []string{"--wav", file}
	return e
}

func newEngine(helper, dir string) *engine {
	// Without a folder every use says so; see ready.
	model, _ := NewModel(dir)
	return &engine{helper: helper, model: model, readyLimit: readyLimit, startLimit: startLimit}
}

func (e *engine) Status(context.Context) error {
	_, err := e.check()
	return err
}

// check returns the helper's path when everything needed is there.
func (e *engine) check() (string, error) {
	// The helper is compiled for these; without them it would just crash.
	if runtime.GOARCH == "amd64" && !(cpu.X86.HasAVX2 && cpu.X86.HasFMA && cpu.X86.HasBMI2) {
		return "", errors.New("this computer's processor is too old for the voice model")
	}
	path, err := findHelper(e.helper)
	if err != nil {
		return "", err
	}
	if e.model == nil {
		return "", errors.New("there is no folder for the voice model")
	}
	return path, e.model.Status()
}

func findHelper(helper string) (string, error) {
	missing := errors.New("the fazai-voice program isn't installed")
	if helper != "" {
		path, err := filepath.Abs(helper)
		if err != nil || !isProgram(path) {
			return "", missing
		}
		return path, nil
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dir := filepath.Dir(exe)
		for _, path := range []string{filepath.Join(dir, helperName), filepath.Join(dir, "..", "lib", "fazai", helperName)} {
			if isProgram(path) {
				return path, nil
			}
		}
	}
	// LookPath reports an error for a match in the current folder, which anyone may have put there.
	if path, err := exec.LookPath(helperName); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	return "", missing
}

func isProgram(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0)
}

// Voices lists the model's voice, downloaded or not: Status tells that.
func (e *engine) Voices(context.Context) ([]speech.Voice, int, error) {
	return []speech.Voice{{ID: voiceID, Name: ModelName, Lang: "en-US"}}, 0, nil
}

func (e *engine) Speak(ctx context.Context, u speech.Utterance) error {
	if lang, _, _ := strings.Cut(strings.ToLower(u.Lang), "-"); lang != "en" && lang != "" {
		return speech.ErrNoVoice
	}
	if u.Voice != "" && u.Voice != voiceID {
		return errors.New("the chosen voice isn't one of the local model's")
	}
	if utf8.RuneCountInString(u.Text) > maxText {
		return errors.New("the line is too long to speak")
	}
	if !Speakable(u.Text) {
		return nil // nothing to say, and the model would make a noise of it
	}
	j := &job{started: make(chan struct{}), done: make(chan struct{})}
	e.mu.Lock()
	switch {
	case ctx.Err() != nil:
		e.mu.Unlock()
		return speech.ErrStopped
	case e.closed:
		e.mu.Unlock()
		return errClosed
	case e.cur != nil:
		e.mu.Unlock()
		return errors.New("the voice engine is already speaking")
	}
	e.lastID++
	j.id = e.lastID
	e.cur = j
	e.mu.Unlock()

	p, err := e.running(ctx, j)
	if err == nil {
		err = e.give(p, j, u)
	}
	if err != nil {
		e.finish(j, err)
		return j.err
	}
	e.follow(ctx, p, j, playLimit(u))
	return j.err
}

// Speakable reports whether text has anything to say. Speak leaves other lines out.
func Speakable(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}

// give hands the line to the helper, unless it was stopped before. Under the lock, so that a Stop
// either comes first and the helper never gets the line, or finds the helper to stop.
func (e *engine) give(p *process, j *job, u speech.Utterance) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if j.stopping {
		return speech.ErrStopped
	}
	j.proc = p
	return p.speak(j, request{Op: "speak", ID: j.id, Text: u.Text, Speed: min(max(u.Speed, 50), 200), Volume: min(max(u.Volume, 1), 100)})
}

// playLimit is longer than any real line takes, even one read letter by letter.
func playLimit(u speech.Utterance) time.Duration {
	perLetter := 400 * time.Millisecond * 100 / time.Duration(min(max(u.Speed, 50), 200))
	return 30*time.Second + time.Duration(utf8.RuneCountInString(u.Text))*perLetter
}

// follow waits for the end of a line the helper was given.
func (e *engine) follow(ctx context.Context, p *process, j *job, limit time.Duration) {
	overdue := time.NewTimer(e.startLimit)
	defer overdue.Stop()
	started := j.started
	for {
		select {
		case <-j.done:
			return
		case <-started:
			started = nil
			overdue.Reset(limit)
		case <-overdue.C:
			_ = e.finishAfterKill(p, j, errors.New("the voice program didn't answer in time"))
			return
		case <-ctx.Done():
			grace, cancel := context.WithTimeout(context.Background(), cancelGrace)
			_ = e.silence(grace, j)
			cancel()
			return
		}
	}
}

// running returns a helper that is ready for a line, and starts one when there is none.
func (e *engine) running(ctx context.Context, j *job) (*process, error) {
	e.mu.Lock()
	p, rests := e.proc, e.rests
	if p != nil {
		select {
		case <-p.exited:
			p = nil
		default:
		}
	}
	if p == nil {
		// Counted before it runs, so that Close waits for it too.
		if e.closed {
			e.mu.Unlock()
			return nil, errClosed
		}
		e.procs.Add(1)
		e.mu.Unlock()
		var err error
		if p, err = e.start(); err != nil {
			e.procs.Done()
			return nil, err
		}
		go func() { <-p.exited; e.procs.Done() }()
		e.mu.Lock()
		if e.rests != rests {
			e.mu.Unlock()
			p.quit()
			return nil, speech.ErrStopped
		}
		e.proc = p
	}
	e.mu.Unlock()

	late := time.NewTimer(e.readyLimit)
	defer late.Stop()
	select {
	case <-p.ready:
		return p, nil
	case <-j.done:
		// Stopped: nothing plays yet, and the helper may load on for the next line.
		return nil, speech.ErrStopped
	case <-ctx.Done():
		return nil, speech.ErrStopped
	case <-p.exited:
		return nil, p.err
	case <-late.C:
		err := errors.New("the voice program didn't start in time")
		p.end(err)
		// Else the next line could still find it.
		select {
		case <-p.exited:
		case <-time.After(killLimit):
		}
		return nil, err
	}
}

func (e *engine) start() (*process, error) {
	path, err := e.check()
	if err != nil {
		return nil, err
	}
	return startProcess(path, append(e.args[:len(e.args):len(e.args)], e.model.Path()), e.finish)
}

// finish ends a line. Only the first call counts.
func (e *engine) finish(j *job, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if j.ended {
		return
	}
	j.ended = true
	// Whatever went wrong while it was being stopped is no failure of the line.
	if err != nil && j.stopping {
		err = speech.ErrStopped
	}
	j.err = err
	// Before done, so that whoever waited for the end can speak the next line at once.
	if e.cur == j {
		e.cur = nil
	}
	close(j.done)
}

// Stop returns once nothing can be heard. It kills the helper when ctx ends first.
func (e *engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	j := e.cur
	e.mu.Unlock()
	if j == nil {
		return nil
	}
	return e.silence(ctx, j)
}

func (e *engine) silence(ctx context.Context, j *job) error {
	e.mu.Lock()
	p := j.proc
	j.stopping = true
	e.mu.Unlock()
	if p == nil {
		e.finish(j, speech.ErrStopped)
		return nil
	}
	p.stop(j.id)
	select {
	case <-j.done:
		return nil
	case <-ctx.Done():
	}
	return e.finishAfterKill(p, j, speech.ErrStopped)
}

// finishAfterKill ends the helper and with it the line, for the reason err.
func (e *engine) finishAfterKill(p *process, j *job, err error) error {
	p.end(err)
	select {
	case <-j.done:
	case <-time.After(killLimit):
		e.finish(j, err)
		return errors.New("the voice program can't be ended")
	}
	return nil
}

// Rest lets the helper go. A line that is playing ends with it.
func (e *engine) Rest() {
	e.mu.Lock()
	p, j := e.proc, e.cur
	e.proc = nil
	e.rests++
	waiting := false
	if j != nil {
		j.stopping = true
		waiting = j.proc == nil
	}
	e.mu.Unlock()
	if p != nil {
		p.quit()
	}
	if waiting {
		e.finish(j, speech.ErrStopped)
	}
}

// Close ends the engine and returns once no helper is left.
func (e *engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.Rest()
	gone := make(chan struct{})
	go func() { e.procs.Wait(); close(gone) }()
	select {
	case <-gone:
		return nil
	case <-time.After(quitGrace + killLimit):
		return errors.New("the voice program can't be ended")
	}
}
