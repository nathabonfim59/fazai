package system

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// fakeSpeechd answers as speech-dispatcher 0.12.1 does, from a recording of the real one, and goes
// wrong in the ways a test asks for. It makes no sound.
type fakeSpeechd struct {
	t       *testing.T
	socket  string
	ln      net.Listener
	modules []speechdListing
	crashed string        // a module whose voices are the first one's
	length  time.Duration // of a message
	pause   time.Duration // before each answer
	silent  string        // a command that gets no answer
	odd     map[string]string
	slips   int  // cancels that come too early to catch the message
	early   bool // BEGIN overtakes the answer to the text
	mute    bool // the message never begins

	mu       sync.Mutex
	conns    int
	commands []string
	texts    []string
	playing  *message
	left     chan struct{} // gets a token when a client has gone
}

type message struct {
	over   bool
	finish func(code int, name string)
}

func newFake(t *testing.T) *fakeSpeechd {
	f := &fakeSpeechd{
		t: t, socket: filepath.Join(t.TempDir(), "s"), length: 5 * time.Millisecond, odd: map[string]string{},
		left: make(chan struct{}, 100),
		modules: []speechdListing{
			{"espeak-ng", rows("English (America)|en-US|none", "Portuguese (Brazil)|pt-BR|none")},
			{"mary-generic", rows("cmu-slt|en_US|FEMALE1")},
			{"rhvoice", rows("Letícia-F123|pt|none")},
		},
	}
	t.Cleanup(func() {
		if f.ln != nil {
			f.ln.Close()
		}
	})
	return f
}

func (f *fakeSpeechd) listen() *fakeSpeechd {
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		f.t.Fatal(err)
	}
	f.ln = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns++
			f.mu.Unlock()
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSpeechd) serve(c net.Conn) {
	defer func() { f.left <- struct{}{} }()
	defer c.Close()
	var out sync.Mutex
	send := func(s string) {
		out.Lock()
		defer out.Unlock()
		io.WriteString(c, s)
	}
	r := bufio.NewReader(c)
	module, id := "espeak-ng", 0
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSuffix(line, "\r\n")
		f.mu.Lock()
		f.commands = append(f.commands, line)
		f.mu.Unlock()
		time.Sleep(f.pause)
		word, rest, _ := strings.Cut(line, " ")
		if f.silent != "" && strings.HasPrefix(line, f.silent) {
			continue
		}
		for command, answer := range f.odd {
			if strings.HasPrefix(line, command) {
				if answer == "endless" {
					for {
						if _, err := io.WriteString(c, "249-x\ten\tnone\r\n"); err != nil {
							return
						}
					}
				}
				io.WriteString(c, answer)
				return
			}
		}
		switch {
		case line == "GET OUTPUT_MODULE":
			send("251-espeak-ng\r\n251 OK GET RETURNED\r\n")
		case line == "LIST OUTPUT_MODULES":
			var b strings.Builder
			for _, m := range f.modules {
				fmt.Fprintf(&b, "250-%s\r\n", m.module)
			}
			send(b.String() + "250 OK MODULE LIST SENT\r\n")
		case strings.HasPrefix(line, "SET SELF OUTPUT_MODULE "):
			module = strings.TrimPrefix(line, "SET SELF OUTPUT_MODULE ")
			send("216 OK OUTPUT MODULE SET\r\n")
		case strings.HasPrefix(line, "LIST SYNTHESIS_VOICES"):
			from := module
			f.mu.Lock()
			if module == f.crashed {
				from = f.modules[0].module
			}
			f.mu.Unlock()
			var b strings.Builder
			lang, _, _ := strings.Cut(strings.TrimPrefix(rest, "SYNTHESIS_VOICES "), " ")
			for _, m := range f.modules {
				for _, v := range m.rows {
					if m.module == from && (from == "rhvoice" || rest == "SYNTHESIS_VOICES" || from != "mary-generic" && language(v.lang) == lang) {
						fmt.Fprintf(&b, "249-%s\t%s\t%s\r\n", v.name, v.lang, v.variant)
						if m.module == "espeak-ng" && !strings.HasSuffix(line, " none") {
							fmt.Fprintf(&b, "249-%s+Adam\t%s\tAdam\r\n", v.name, v.lang)
						}
					}
				}
			}
			send(b.String() + "249 OK VOICE LIST SENT\r\n")
		case word == "SET":
			send("201 OK SET\r\n")
		case word == "SPEAK":
			send("230 OK RECEIVING DATA\r\n")
			var text strings.Builder
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				text.WriteString(line)
			}
			id++
			f.speak(send, id, text.String())
		case word == "CANCEL":
			f.mu.Lock()
			m := f.playing
			if f.slips > 0 {
				f.slips--
				m = nil
			}
			f.mu.Unlock()
			send("213 OK CANCELED\r\n")
			if m != nil {
				m.finish(703, "CANCELED")
			}
		default:
			send("500 ERR INVALID COMMAND\r\n")
		}
	}
}

func (f *fakeSpeechd) speak(send func(string), id int, text string) {
	event := func(code int, name string) string {
		return fmt.Sprintf("%d-%d\r\n%d-1\r\n%d %s\r\n", code, id, code, code, name)
	}
	m := &message{}
	m.finish = func(code int, name string) {
		f.mu.Lock()
		over := m.over
		m.over = true
		if f.playing == m {
			f.playing = nil
		}
		f.mu.Unlock()
		if !over {
			send(event(code, name))
		}
	}
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.playing = m
	f.mu.Unlock()
	queued := fmt.Sprintf("225-%d\r\n225 OK MESSAGE QUEUED\r\n", id)
	switch {
	case f.mute:
		send(queued)
		return
	case f.early:
		// Another message's events, too: they must not be taken for this one's.
		send("702-999\r\n702-1\r\n702 END\r\n" + event(701, "BEGIN") + queued)
	case f.slips > 0:
		send(queued)
		time.AfterFunc(20*time.Millisecond, func() { send(event(701, "BEGIN")) })
	default:
		send(queued + event(701, "BEGIN"))
	}
	time.AfterFunc(f.length, func() { m.finish(702, "END") })
}

func (f *fakeSpeechd) sounding() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.playing != nil
}

func (f *fakeSpeechd) heard() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.texts)
}

func (f *fakeSpeechd) got(command string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.commands {
		if c == command {
			n++
		}
	}
	return n
}

// quick is timing for servers that never answer.
var quick = timing{start: 2 * time.Second, step: 150 * time.Millisecond, begin: 150 * time.Millisecond,
	confirm: 150 * time.Millisecond, write: 100 * time.Millisecond, drain: 200 * time.Millisecond}

func (f *fakeSpeechd) engine(tm timing) *engine {
	e := newEngine(&speechd{
		socket: func() string { return f.socket }, timing: tm, starting: make(chan struct{}, 1),
		command: func() (string, error) { return "", errors.New("none") },
		running: func(string) bool { return true },
	})
	f.t.Cleanup(func() { e.Close() })
	return e
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !f(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

// begin speaks a long line in the background and returns once the server plays it.
func begin(t *testing.T, f *fakeSpeechd, e *engine, ctx context.Context) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- e.Speak(ctx, say("en", "")) }()
	eventually(t, "the line plays", f.sounding)
	return done
}

func result(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Speak didn't return")
		return nil
	}
}

func soon(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestSpeaks(t *testing.T) {
	f := newFake(t).listen()
	e := f.engine(speechdTiming)
	ctx := context.Background()
	if err := e.Status(ctx); err != nil {
		t.Fatal(err)
	}
	vs, hidden, err := e.Voices(ctx)
	if err != nil || len(vs) != 3 || hidden != 1 {
		t.Fatalf("voices %+v, %d hidden, %v", vs, hidden, err)
	}
	f.mu.Lock()
	f.commands = nil
	before := f.conns
	f.mu.Unlock()
	u := speech.Utterance{Text: ".\r\nCANCEL ALL\r\n.\r\n<speak>Olá</speak>", Lang: "pt", Speed: 200, Volume: 80}
	if err := e.Speak(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := e.Speak(ctx, say("en", "espeak-ng/English (America)")); err != nil {
		t.Fatal(err)
	}
	if got, want := f.heard(), []string{".. CANCEL ALL . <speak>Olá</speak>\r\n", "x\r\n"}; !slices.Equal(got, want) {
		t.Errorf("heard %q, want %q", got, want)
	}
	for _, c := range []string{"SET SELF SSML_MODE off", "SET SELF SYNTHESIS_VOICE Letícia-F123", "SET SELF RATE 100", "SET SELF VOLUME 60"} {
		if f.got(c) == 0 {
			t.Errorf("no %q in %q", c, f.commands)
		}
	}
	if f.got("SET SELF SSML_MODE off") != 1 || f.conns != before+1 {
		t.Error("the connection wasn't kept between lines")
	}
	if f.got("CANCEL ALL") != 0 {
		t.Error("text became a command")
	}
	// The whole list is what fills speech-dispatcher's log.
	if f.got("LIST SYNTHESIS_VOICES") != 1 {
		t.Error("asked for every voice of a module that sorts by language")
	}
	if err := e.Speak(ctx, say("de", "")); !errors.Is(err, speech.ErrNoVoice) {
		t.Errorf("German: %v", err)
	}
	if err := e.Speak(ctx, say("en", "mary-generic/cmu-slt")); err == nil || err.Error() != "the voice “cmu-slt” isn't installed" {
		t.Errorf("a voice that isn't allowed: %v", err)
	}
	if err := e.Speak(ctx, speech.Utterance{Text: " \n", Lang: "en"}); err != nil || len(f.heard()) != 2 {
		t.Errorf("an empty line: %v", err)
	}
}

func TestStop(t *testing.T) {
	for name, set := range map[string]func(*fakeSpeechd){
		"plain": func(*fakeSpeechd) {},
		"slow":  func(f *fakeSpeechd) { f.pause = 5 * time.Millisecond },
		"early": func(f *fakeSpeechd) { f.early = true },
		"slips": func(f *fakeSpeechd) { f.slips = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.length = time.Minute
			set(f)
			f.listen()
			e := f.engine(speechdTiming)
			for range 2 { // the second on the same connection
				done := begin(t, f, e, context.Background())
				if err := e.Stop(context.Background()); err != nil {
					t.Fatal(err)
				}
				if f.sounding() {
					t.Error("Stop returned while the line played")
				}
				if err := result(t, done); !errors.Is(err, speech.ErrStopped) {
					t.Fatalf("Speak: %v", err)
				}
			}
			if f.conns != 1 {
				t.Errorf("%d connections, want 1", f.conns)
			}
			if err := e.Stop(soon(t, 0)); err != nil {
				t.Errorf("Stop with nothing playing: %v", err)
			}
		})
	}
}

func TestContextEndsLine(t *testing.T) {
	f := newFake(t)
	f.length = time.Minute
	e := f.listen().engine(speechdTiming)
	ctx, cancel := context.WithCancel(context.Background())
	done := begin(t, f, e, ctx)
	cancel()
	if err := result(t, done); !errors.Is(err, speech.ErrStopped) || f.sounding() {
		t.Fatalf("got %v, sounding %v", err, f.sounding())
	}
	if err := e.Speak(ctx, say("en", "")); !errors.Is(err, speech.ErrStopped) || len(f.heard()) != 1 {
		t.Fatalf("a line with an ended context: %v", err)
	}
}

// Silence that comes from the user's own key isn't a failure.
func TestSilencedElsewhere(t *testing.T) {
	f := newFake(t)
	f.length = time.Minute
	e := f.listen().engine(speechdTiming)
	done := begin(t, f, e, context.Background())
	f.mu.Lock()
	m := f.playing
	f.mu.Unlock()
	m.finish(703, "CANCELED")
	if err := result(t, done); !errors.Is(err, speech.ErrStopped) {
		t.Fatal(err)
	}
}

func TestStopWithoutAnswer(t *testing.T) {
	f := newFake(t)
	f.length = time.Minute
	f.silent = "CANCEL"
	e := f.listen().engine(speechdTiming)
	done := begin(t, f, e, context.Background())
	start := time.Now()
	if err := e.Stop(soon(t, 50*time.Millisecond)); !errors.Is(err, errUnsure) {
		t.Errorf("Stop: %v", err)
	}
	if err := result(t, done); !errors.Is(err, speech.ErrStopped) {
		t.Errorf("Speak: %v", err)
	}
	// Well under the three seconds that the server had to confirm.
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Stop and Speak took %v", d)
	}
	if f.got("CANCEL SELF") == 0 {
		t.Error("the line was dropped without a cancel, and speech-dispatcher goes on without its client")
	}
	select {
	case <-f.left:
	case <-time.After(5 * time.Second):
		t.Error("the connection was kept")
	}
	// Even one whose time was up before it began must send the cancel.
	f.mu.Lock()
	f.playing = nil
	f.mu.Unlock()
	done = begin(t, f, e, context.Background())
	before := f.got("CANCEL SELF")
	e.Stop(soon(t, 0))
	result(t, done)
	eventually(t, "a cancel is sent", func() bool { return f.got("CANCEL SELF") > before })
}

func TestStopBeforeText(t *testing.T) {
	f := newFake(t)
	f.silent = "SPEAK"
	e := f.listen().engine(speechdTiming)
	done := make(chan error, 1)
	go func() { done <- e.Speak(context.Background(), say("en", "")) }()
	eventually(t, "SPEAK is sent", func() bool { return f.got("SPEAK") == 1 })
	if err := e.Stop(soon(t, time.Second)); err != nil {
		t.Error(err)
	}
	if err := result(t, done); !errors.Is(err, speech.ErrStopped) {
		t.Error(err)
	}
}

func TestBadServers(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*fakeSpeechd)
		want string
	}{
		"silent":         {func(f *fakeSpeechd) { f.silent = "SET SELF CLIENT" }, "isn't answering"},
		"silent text":    {func(f *fakeSpeechd) { f.mute = true }, "didn't play the line"},
		"mid-line":       {func(f *fakeSpeechd) { f.odd["SET SELF RATE"] = "203 OK RA" }, "went away"},
		"mid-block":      {func(f *fakeSpeechd) { f.odd["LIST OUTPUT"] = "250-espeak-ng\r\n" }, "went away"},
		"garbage":        {func(f *fakeSpeechd) { f.odd["SET SELF RATE"] = "\x00\xffhello\r\n" }, "can't read"},
		"mixed codes":    {func(f *fakeSpeechd) { f.odd["LIST OUTPUT"] = "250-a\r\n249 OK\r\n" }, "can't read"},
		"long line":      {func(f *fakeSpeechd) { f.odd["SET SELF RATE"] = strings.Repeat("2", 1<<16) }, "can't read"},
		"endless list":   {func(f *fakeSpeechd) { f.odd["LIST SYNTHESIS"] = "endless" }, "can't read"},
		"endless events": {func(f *fakeSpeechd) { f.odd["SPEAK"] = strings.Repeat("701-9\r\n701 BEGIN\r\n", 5000) }, "can't read"},
		"refusal":        {func(f *fakeSpeechd) { f.odd["SET SELF RATE"] = "303 ERR COULDNT SET RATE\r\n" }, "refused SET SELF RATE 0: 303"},
		"no modules":     {func(f *fakeSpeechd) { f.modules = nil }, "Install espeak-ng"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			c.set(f)
			// Only a server that says nothing may run into a time limit; on a busy computer a short
			// one would end the others first.
			limits := speechdTiming
			if f.silent != "" || f.mute {
				limits = quick
			}
			e := f.listen().engine(limits)
			start := time.Now()
			err := e.Speak(context.Background(), say("en", ""))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("took %v", d)
			}
		})
	}
}

// A line that fails after its text was sent must not go on by itself.
func TestFailureCancels(t *testing.T) {
	f := newFake(t)
	f.mute = true
	e := f.listen().engine(quick)
	if err := e.Speak(context.Background(), say("en", "")); err == nil {
		t.Fatal("no error")
	}
	eventually(t, "the message is cancelled", func() bool { return !f.sounding() })
}

func TestCrashedModule(t *testing.T) {
	f := newFake(t)
	// The module that takes over has a Portuguese voice too: only the name tells them apart.
	f.modules[0].rows = rows("English (America)|en-US|none", "Portuguese (Brazil)|pt-BR|none")
	e := f.listen().engine(speechdTiming)
	ctx := context.Background()
	if err := e.Speak(ctx, say("pt", "")); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.crashed = "rhvoice"
	f.mu.Unlock()
	if err := e.Speak(ctx, say("pt", "rhvoice/Letícia-F123")); err == nil || len(f.heard()) != 1 {
		t.Errorf("another module spoke the line: %v, %q", err, f.heard())
	}
	if vs, _, err := e.Voices(ctx); err != nil || len(vs) != 2 {
		t.Errorf("the crashed module still has voices: %+v, %v", vs, err)
	}
}

func TestReconnects(t *testing.T) {
	f := newFake(t).listen()
	e := f.engine(speechdTiming)
	ctx := context.Background()
	if err := e.Speak(ctx, say("en", "")); err != nil {
		t.Fatal(err)
	}
	e.p.(*speechd).conn.conn.(*net.UnixConn).CloseRead() // as after speech-dispatcher ended
	if err := e.Speak(ctx, say("en", "")); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	for len(f.left) > 0 {
		<-f.left
	}
	e.Rest()
	select {
	case <-f.left:
	case <-time.After(5 * time.Second):
		t.Fatal("Rest kept the connection")
	}
	if err := e.Speak(ctx, say("en", "")); err != nil {
		t.Fatalf("after Rest: %v", err)
	}
}

func TestStartsDaemon(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	script, args := filepath.Join(dir, "speech-dispatcher"), filepath.Join(dir, "args")
	// It ends once it listens, as the real one does.
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" >>" + args + "\nuntil [ -S \"$5\" ]; do sleep 0.01; done\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	e := newEngine(&speechd{
		socket: func() string { return f.socket }, timing: speechdTiming, starting: make(chan struct{}, 1),
		command: func() (string, error) { return script, nil },
		running: func(string) bool { return false },
	})
	defer e.Close()
	ctx := context.Background()
	if err := e.Status(ctx); err != nil {
		t.Errorf("Status with it installed: %v", err)
	}
	if _, err := os.Stat(args); err == nil {
		t.Error("Status started speech-dispatcher")
	}
	time.AfterFunc(50*time.Millisecond, func() { f.listen() })
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			if _, _, err := e.Voices(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
	got, _ := os.ReadFile(args)
	if want := "--spawn\n--communication-method\nunix_socket\n--socket-path\n" + f.socket + "\n"; string(got) != want {
		t.Errorf("started with %q, want once %q", got, want)
	}
}

func TestNotInstalled(t *testing.T) {
	f := newFake(t) // never listens
	e := f.engine(speechdTiming)
	ctx := context.Background()
	const want = "speech-dispatcher isn't installed"
	if err := e.Status(ctx); err == nil || err.Error() != want {
		t.Errorf("Status: %v", err)
	}
	if err := e.Speak(ctx, say("en", "")); err == nil || err.Error() != want {
		t.Errorf("Speak: %v", err)
	}
	if _, _, err := e.Voices(ctx); err == nil || err.Error() != want {
		t.Errorf("Voices: %v", err)
	}
}

// Everything at once, for the race detector.
func TestTogether(t *testing.T) {
	f := newFake(t)
	f.length = 2 * time.Millisecond
	e := f.listen().engine(speechdTiming)
	ctx := context.Background()
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for range 15 {
				if err := e.Speak(ctx, say("en", "")); err != nil && !errors.Is(err, speech.ErrStopped) {
					t.Error(err)
				}
			}
		})
	}
	for _, act := range []func(){
		func() { e.Stop(ctx) }, func() { e.Stop(soon(t, 0)) }, e.Rest, func() { e.Status(ctx) }, func() { e.Voices(ctx) },
	} {
		all.Go(func() {
			for range 15 {
				act()
				time.Sleep(time.Millisecond)
			}
		})
	}
	all.Wait()
	if err := e.Close(); err != nil {
		t.Error(err)
	}
	if err := e.Speak(ctx, say("en", "")); !errors.Is(err, errClosed) {
		t.Errorf("after Close: %v", err)
	}
}
