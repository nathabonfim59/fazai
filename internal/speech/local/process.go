package local

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

const (
	// The longest line of the helper; a real one has under 200 bytes.
	maxEvent = 16 << 10
	// Lines that answer nothing. Past this many the helper is broken, and reading on would only
	// use the processor.
	maxStrange = 50
	// How long the helper may take to leave when its input closes, which it does at once.
	quitGrace = 500 * time.Millisecond
)

var (
	errCrashed = errors.New("the voice program stopped unexpectedly")
	errGarbled = errors.New("the voice program sent something fazai doesn't understand")
)

// failures are the helper's error codes in words for the user. Its own words are kept apart
// (Detail): they are technical.
var failures = map[string]string{
	"model":  "the voice model can't be loaded; removing it and downloading it again may help",
	"output": "there is no working sound output",
	"speech": "the voice model couldn't say this",
	"file":   "the sound file couldn't be written",
}

// helperError is a failure the helper reported itself.
type helperError struct{ code, detail string }

func (e *helperError) Error() string {
	if s := failures[e.code]; s != "" {
		return s
	}
	return "the voice program had a problem"
}

// Detail is the technical reason behind err, or "". It is for a terminal, not for the capsule.
func Detail(err error) string {
	if he := (*helperError)(nil); errors.As(err, &he) {
		return strings.ToValidUTF8(he.detail, "")
	}
	return ""
}

type request struct {
	Op     string `json:"op"`
	ID     uint64 `json:"id"`
	Text   string `json:"text,omitempty"`
	Speed  int    `json:"speed,omitempty"`
	Volume int    `json:"volume,omitempty"`
}

type event struct {
	Event  string `json:"event"`
	ID     uint64 `json:"id"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// job is one Speak: a line on its way through the engine.
type job struct {
	id      uint64
	started chan struct{} // closed when the sound begins
	done    chan struct{} // closed when nothing of it can be heard any more; err is set before
	err     error
	// Guarded by the engine's mutex. proc is the helper that was given the line.
	proc            *process
	stopping, ended bool
	// Guarded by the process's mutex.
	begun bool
}

// process is one run of the helper. Its reader goroutine owns the ending: it alone reaps it.
type process struct {
	stdin io.WriteCloser
	kill  func() // may be called at any time, also after the end
	ended func(*job, error)
	ready chan struct{}
	// exited is closed once the helper is reaped; err is set before and says why it ended.
	exited chan struct{}
	err    error

	mu    sync.Mutex // guards job and orders writes to stdin
	job   *job       // the line the helper was given
	quits bool       // it was told to leave
	why   error      // why fazai ended it, when it did
}

// startProcess runs the helper. ended is called once for each line it was given, when nothing of
// the line can be heard any more.
func startProcess(path string, args []string, ended func(*job, error)) (*process, error) {
	cmd := exec.Command(path, args...)
	// The root and not fazai's own folder, which could then not be unmounted or deleted.
	cmd.Dir = filepath.VolumeName(path) + string(filepath.Separator)
	cmd.Env = helperEnv(os.Environ())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// stderr goes nowhere: the sound libraries chat there, and a crash message can hold the text.
	kill, release, err := startOwned(cmd)
	if err != nil {
		// Without the path: this is shown to the user.
		if pe := (*os.PathError)(nil); errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("the voice program couldn't be started: %w", err)
	}
	p := &process{stdin: stdin, kill: kill, ended: ended, ready: make(chan struct{}), exited: make(chan struct{})}
	go func() {
		err := p.read(stdout)
		// Also when it only closed its output: a helper that can't answer must not go on.
		p.kill()
		_ = cmd.Wait()
		release()
		p.mu.Lock()
		j := p.job
		p.job, p.quits = nil, true
		if p.err = p.why; p.err == nil {
			p.err = err
		}
		p.mu.Unlock()
		close(p.exited)
		if j != nil {
			ended(j, p.err)
		}
	}()
	return p, nil
}

// read handles the helper's lines until it ends or misbehaves, and returns why.
func (p *process) read(stdout io.Reader) error {
	in := bufio.NewReaderSize(stdout, maxEvent)
	strange, ready := 0, false
	for {
		line, err := in.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return errGarbled
		}
		if err != nil {
			return errCrashed
		}
		var ev event
		if json.Unmarshal(line, &ev) != nil {
			return errGarbled
		}
		if ev.Event == "error" && ev.ID == 0 {
			return &helperError{ev.Code, ev.Detail}
		}
		if ev.Event == "ready" && !ready {
			ready = true
			close(p.ready)
			continue
		}
		if !p.handle(ev) {
			if strange++; strange > maxStrange {
				return errGarbled
			}
		}
	}
}

// handle passes an event on to the line it is about. It reports false for one about no line.
func (p *process) handle(ev event) bool {
	p.mu.Lock()
	j := p.job
	if j == nil || j.id != ev.ID {
		p.mu.Unlock()
		return false
	}
	var err error
	switch ev.Event {
	case "started":
		first := !j.begun
		if first {
			j.begun = true
			close(j.started)
		}
		p.mu.Unlock()
		return first
	case "done":
	case "stopped":
		err = speech.ErrStopped
	case "error":
		err = &helperError{ev.Code, ev.Detail}
	default:
		p.mu.Unlock()
		return false
	}
	p.job = nil
	p.mu.Unlock()
	p.ended(j, err)
	return true
}

// speak gives the helper a line. When it returns nil, ended will be called for it.
func (p *process) speak(j *job, r request) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.quits {
		return errCrashed
	}
	p.job = j
	if err := p.send(r); err != nil {
		p.kill() // the reader then ends the line
	}
	return nil
}

// stop asks for silence; the answer comes through ended.
func (p *process) stop(id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.job != nil && p.job.id == id && p.send(request{Op: "stop", ID: id}) != nil {
		p.kill()
	}
}

// end kills the helper for the reason why.
func (p *process) end(why error) {
	p.mu.Lock()
	if p.why == nil {
		p.why = why
	}
	p.mu.Unlock()
	p.kill()
}

// send writes a request. It can't block for long: the helper has one line and one stop at most
// waiting, which the pipe holds even if it reads nothing.
func (p *process) send(r request) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = p.stdin.Write(append(data, '\n'))
	return err
}

// quit lets the helper leave, and makes it when it doesn't. It doesn't wait.
func (p *process) quit() {
	p.mu.Lock()
	p.quits = true
	p.mu.Unlock()
	_ = p.stdin.Close()
	go func() {
		select {
		case <-p.exited:
		case <-time.After(quitGrace):
			p.kill()
		}
	}()
}

// helperEnv keeps only what the sound system needs: the helper has no use for the rest, such as
// tokens and keys that programs keep there.
func helperEnv(env []string) []string {
	out := []string{} // never nil, which would mean all of it
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		for _, keep := range keptEnv {
			// Windows has its names in any case.
			if strings.EqualFold(name, keep) {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}
