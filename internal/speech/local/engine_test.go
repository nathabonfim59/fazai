package local

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

func TestSpeakUsesOneHelper(t *testing.T) {
	f := newFixture(t, "")
	u := speech.Utterance{Text: "Opening “A & B”\nnow", Lang: "en-GB", Voice: voiceID, Speed: 130, Volume: 40}
	for range 3 {
		if err := f.Speak(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	if runs := f.note("runs"); runs != "x" {
		t.Errorf("%d helpers for 3 lines", len(runs))
	}
	var r request
	if err := json.Unmarshal([]byte(f.note("request")), &r); err != nil {
		t.Fatal(err)
	}
	if want := (request{"speak", 3, u.Text, 130, 40}); r != want {
		t.Errorf("request %+v, want %+v", r, want)
	}
	if args := f.note("args"); args != f.dir {
		t.Errorf("args %q", args)
	}
}

func TestSpeakRefusesWithoutStarting(t *testing.T) {
	f := newFixture(t, "")
	pt, other, long, blank := line("Olá"), line("Hi"), line(strings.Repeat("a", maxText+1)), line(" … ")
	pt.Lang, other.Voice = "pt", "Luciana"
	if err := f.Speak(t.Context(), pt); !errors.Is(err, speech.ErrNoVoice) {
		t.Errorf("Portuguese: %v", err)
	}
	if err := f.Speak(t.Context(), other); err == nil {
		t.Error("spoke with an unknown voice")
	}
	if err := f.Speak(t.Context(), long); err == nil {
		t.Error("spoke an endless line")
	}
	if err := f.Speak(t.Context(), blank); err != nil {
		t.Errorf("nothing to say: %v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.Speak(ended, line("Hi")); !errors.Is(err, speech.ErrStopped) {
		t.Errorf("ended context: %v", err)
	}
	if err := f.Status(t.Context()); err != nil {
		t.Errorf("status: %v", err)
	}
	if err := f.Stop(t.Context()); err != nil {
		t.Errorf("stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "runs")); err == nil {
		t.Error("a helper was started for nothing")
	}
}

func TestStatusSaysWhatIsMissing(t *testing.T) {
	f := newFixture(t, "")
	if err := f.model.Remove(); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"Status": f.Status(t.Context()), "Speak": f.Speak(t.Context(), line("Hi"))} {
		if !errors.Is(err, ErrNotDownloaded) {
			t.Errorf("%s without a model: %v", name, err)
		}
	}
	f.helper = filepath.Join(t.TempDir(), "none")
	if err := f.Status(t.Context()); err == nil || !strings.Contains(err.Error(), "isn't installed") {
		t.Errorf("without a helper: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "runs")); err == nil {
		t.Error("a helper was started without a model")
	}
}

func TestStopWaitsForSilence(t *testing.T) {
	f := newFixture(t, "")
	for range 3 {
		os.Remove(filepath.Join(f.dir, "silent"))
		done := f.begin("long")
		if err := f.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(f.dir, "silent")); err != nil {
			t.Error("Stop returned before the helper was silent")
		}
		// The engine takes the next line at once, also before Speak has returned.
		if err := f.Speak(t.Context(), line("next")); err != nil {
			t.Fatal(err)
		}
		if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
			t.Errorf("Speak: %v", err)
		}
	}
	if runs := f.note("runs"); runs != "x" {
		t.Errorf("%d helpers: a stop must not cost the loaded one", len(runs))
	}
}

func TestStopKillsAHelperThatDoesNotListen(t *testing.T) {
	f := newFixture(t, "deaf")
	done := f.begin("long")
	pid := f.note("pid")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if err := f.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(begin); d > time.Second {
		t.Errorf("took %v", d)
	}
	if alive(pid) {
		t.Error("the helper still runs after Stop")
	}
	if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
		t.Errorf("Speak: %v", err)
	}
	if err := f.Speak(t.Context(), line("again")); err != nil {
		t.Errorf("the next line: %v", err)
	}
}

func TestCancelledContextStops(t *testing.T) {
	for _, mode := range []string{"", "deaf"} {
		f := newFixture(t, mode)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- f.Speak(ctx, line("long")) }()
		f.note("request")
		cancel()
		if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
			t.Errorf("%q: %v", mode, err)
		}
	}
}

// A stop while the helper loads returns at once, and the line is never spoken.
func TestStopWhileStarting(t *testing.T) {
	f := newFixture(t, "slow-start")
	done := make(chan error, 1)
	go func() { done <- f.Speak(t.Context(), line("long")) }()
	f.note("pid")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := f.Stop(ctx); err != nil || ctx.Err() != nil {
		t.Errorf("stop: %v, %v", err, ctx.Err())
	}
	if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
		t.Errorf("Speak: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "request")); err == nil {
		t.Error("the helper got a line that was stopped")
	}
}

// Stops at every moment of a line: afterwards the engine must be silent and usable.
func TestStopAtAnyMoment(t *testing.T) {
	f := newFixture(t, "")
	for i := range 60 {
		if i%20 == 0 {
			f.Rest()
		}
		done := make(chan error, 1)
		go func() { done <- f.Speak(t.Context(), line("long")) }()
		time.Sleep(time.Duration(i%20) * 500 * time.Microsecond)
		// Before Speak is under way there is nothing to stop yet.
		for len(done) == 0 {
			if err := f.Stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
		}
		if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	if err := f.Speak(t.Context(), line("fine")); err != nil {
		t.Error(err)
	}
}

func TestBrokenHelpers(t *testing.T) {
	for mode, want := range map[string]string{
		"crash":         errCrashed.Error(),
		"closed-output": errCrashed.Error(),
		"garbage":       errGarbled.Error(),
		"endless":       errGarbled.Error(),
		"flood":         errGarbled.Error(),
		"no-model":      failures["model"],
		"unspeakable":   failures["speech"],
		"slow-start":    "didn't start in time",
		"mute":          "didn't answer in time",
	} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, mode)
			// A busy machine can take a second to start the helper at all.
			switch mode {
			case "slow-start":
				f.readyLimit = 2 * time.Second
			case "mute":
				f.startLimit = 500 * time.Millisecond
			}
			for range 2 { // the second time after a fresh start
				begin := time.Now()
				err := f.Speak(t.Context(), line("Hi"))
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, want %q", err, want)
				}
				if d := time.Since(begin); d > 5*time.Second {
					t.Errorf("took %v", d)
				}
			}
			if mode == "no-model" {
				if d := Detail(f.Speak(t.Context(), line("Hi"))); d != "bad magic" {
					t.Errorf("detail %q", d)
				}
			}
			pid := f.note("pid")
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if alive(pid) {
				t.Error("the helper is still there")
			}
		})
	}
}

func TestRestAndClose(t *testing.T) {
	for _, mode := range []string{"", "stubborn"} {
		f := newFixture(t, mode)
		if err := f.Speak(t.Context(), line("Hi")); err != nil {
			t.Fatal(err)
		}
		pid := f.note("pid")
		f.Rest()
		for end := time.Now().Add(5 * time.Second); alive(pid); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%q: the helper outlives Rest", mode)
			}
		}
		done := f.begin("long")
		if runs := f.note("runs"); runs != "xx" {
			t.Errorf("%q: %d helpers, want 2", mode, len(runs))
		}
		pid = f.note("pid")
		if err := f.Close(); err != nil {
			t.Error(err)
		}
		if alive(pid) {
			t.Errorf("%q: the helper outlives Close", mode)
		}
		if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
			t.Errorf("%q: Speak: %v", mode, err)
		}
		if err := f.Speak(t.Context(), line("Hi")); err == nil {
			t.Errorf("%q: spoke after Close", mode)
		}
	}
}

func TestCloseWhileStarting(t *testing.T) {
	f := newFixture(t, "slow-start")
	done := make(chan error, 1)
	go func() { done <- f.Speak(t.Context(), line("Hi")) }()
	pid := f.note("pid")
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if alive(pid) {
		t.Error("the helper outlives Close")
	}
	if err := wait(t, done); !errors.Is(err, speech.ErrStopped) {
		t.Errorf("Speak: %v", err)
	}
}

func TestHelperGetsNoSecrets(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "secret-1")
	t.Setenv("HTTPS_PROXY", "http://user:secret-2@proxy")
	f := newFixture(t, "")
	if err := f.Speak(t.Context(), line("Hi")); err != nil {
		t.Fatal(err)
	}
	env := f.note("env")
	if strings.Contains(env, "secret") {
		t.Errorf("the helper's environment:\n%s", env)
	}
	if home := os.Getenv("HOME"); home != "" && !strings.Contains(env, "HOME="+home) {
		t.Error("without HOME the helper can't find the user's sound settings")
	}
}

func TestFindHelper(t *testing.T) {
	dir := t.TempDir()
	path := linkSelf(t, dir, helperName)
	t.Setenv("PATH", dir)
	if got, err := findHelper(""); err != nil || got != path {
		t.Errorf("in PATH: %q, %v", got, err)
	}
	t.Setenv("PATH", "")
	if got, err := findHelper(""); err == nil {
		t.Errorf("found %q", got)
	}
	if _, err := findHelper(dir); err == nil {
		t.Error("took a folder")
	}
	// A helper in the current folder could be anyone's.
	t.Chdir(dir)
	t.Setenv("PATH", ".")
	if got, err := findHelper(""); err == nil {
		t.Errorf("found %q in the current folder", got)
	}
}

// A Stop between the helper being ready and the line being handed to it: the line must not reach
// the helper, or it would play after Stop said that nothing can be heard.
func TestStopRightBeforeTheHelperGetsTheLine(t *testing.T) {
	f := newFixture(t, "")
	if err := f.Speak(t.Context(), line("first")); err != nil {
		t.Fatal(err)
	}
	// What Speak does, with the Stop in the one place a test can't hit by timing.
	e := f.engine
	j := &job{id: 99, started: make(chan struct{}), done: make(chan struct{})}
	e.mu.Lock()
	e.cur = j
	e.mu.Unlock()
	p, err := e.running(t.Context(), j)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.give(p, j, line("second")); !errors.Is(err, speech.ErrStopped) {
		t.Errorf("give after a stop: %v", err)
	}
	if err := f.Speak(t.Context(), line("third")); err != nil {
		t.Errorf("the next line: %v", err)
	}
}
