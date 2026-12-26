package local

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// The fake helper is this test binary under the helper's name. The engine gives it no variables of
// the tests, so it finds what to do in the model folder: in "mode", if there is one.
func TestMain(m *testing.M) {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "fazai-voice":
		fakeHelper(os.Args[1:])
		os.Exit(0)
	case "fake-fazai":
		fakeFazai(os.Args[1], os.Args[2])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeHelper(args []string) {
	dir := args[len(args)-1]
	note := func(name, text string) { _ = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600) }
	runs, _ := os.ReadFile(filepath.Join(dir, "runs"))
	note("runs", string(runs)+"x")
	note("env", strings.Join(os.Environ(), "\n"))
	note("args", strings.Join(args, "\n"))
	note("pid", strconv.Itoa(os.Getpid()))
	data, _ := os.ReadFile(filepath.Join(dir, "mode"))
	mode := string(data)
	say := func(format string, a ...any) { fmt.Printf(format+"\n", a...) }

	switch mode {
	case "no-model":
		say(`{"event":"error","id":0,"code":"model","detail":"bad magic"}`)
		return
	case "slow-start":
		time.Sleep(time.Hour)
	case "garbage":
		say("Segmentation fault")
		time.Sleep(time.Hour)
	case "endless":
		for {
			if _, err := os.Stdout.Write(make([]byte, 4096)); err != nil {
				return
			}
		}
	}
	say(`{"event":"ready"}`)
	stop := make(chan uint64, 10)
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			if mode == "stubborn" {
				time.Sleep(time.Hour)
			}
			return
		}
		var r request
		if json.Unmarshal(line, &r) != nil {
			return
		}
		if r.Op == "stop" {
			stop <- r.ID
			continue
		}
		note("request", string(line))
		switch mode {
		case "crash":
			os.Exit(3)
		case "mute":
			continue
		case "flood":
			for {
				say(`{"event":"started","id":%d}`, r.ID)
			}
		case "closed-output":
			os.Stdout.Close()
			continue
		case "unspeakable":
			say(`{"event":"error","id":%d,"code":"speech","detail":"nan"}`, r.ID)
			continue
		}
		say(`{"event":"started","id":%d}`, r.ID)
		go func() {
			long := time.Duration(0)
			if strings.HasPrefix(r.Text, "long") {
				long = time.Hour
			}
			select {
			case <-time.After(long):
				say(`{"event":"done","id":%d}`, r.ID)
			case id := <-stop:
				if mode == "deaf" {
					return
				}
				time.Sleep(30 * time.Millisecond)
				note("silent", "yes")
				say(`{"event":"stopped","id":%d}`, id)
			}
		}()
	}
}

// linkSelf puts this binary into dir under another name.
func linkSelf(t *testing.T, dir, name string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(exe, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	return path
}

// tiny stands in for the model's files.
var tiny = []modelFile{{name: "config.json", size: 2, sha256: "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"}}

func putTiny(t *testing.T, m *Model) {
	t.Helper()
	m.files = tiny
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir, "config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	*engine
	t   *testing.T
	dir string // the model folder, where the fake leaves its notes
}

func newFixture(t *testing.T, mode string) *fixture {
	t.Helper()
	dir := t.TempDir()
	e := newEngine(linkSelf(t, dir, helperName), dir)
	putTiny(t, e.model)
	if mode != "" {
		if err := os.WriteFile(filepath.Join(e.model.dir, "mode"), []byte(mode), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.check(); err != nil {
		t.Skip(err) // a processor the helper isn't built for
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	return &fixture{e, t, e.model.dir}
}

// note returns what the fake wrote, waiting for it.
func (f *fixture) note(name string) string {
	f.t.Helper()
	return waitNote(f.t, filepath.Join(f.dir, name))
}

func waitNote(t *testing.T, path string) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return string(data)
		}
	}
	t.Fatalf("no %s", filepath.Base(path))
	return ""
}

func line(text string) speech.Utterance {
	return speech.Utterance{Text: text, Lang: "en", Speed: 100, Volume: 80}
}

// begin speaks in the background and returns once the sound has begun.
func (f *fixture) begin(text string) chan error {
	f.t.Helper()
	done := make(chan error, 1)
	go func() { done <- f.Speak(f.t.Context(), line(text)) }()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		f.mu.Lock()
		j := f.cur
		f.mu.Unlock()
		if j != nil {
			select {
			case <-j.started:
				return done
			case <-time.After(10 * time.Second):
			}
		}
	}
	f.t.Fatal("the line never began")
	return nil
}

func wait(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Speak doesn't return")
		return nil
	}
}
