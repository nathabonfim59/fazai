package system

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// timing is how long speech-dispatcher may take.
type timing struct {
	start   time.Duration // to start and listen
	step    time.Duration // for a group of commands
	begin   time.Duration // from the text to its first sound; other programs' speech comes first
	confirm time.Duration // from CANCEL to silence
	write   time.Duration
	drain   time.Duration // to read what was sent before a connection was given up
}

var speechdTiming = timing{
	start: 10 * time.Second, step: 5 * time.Second, begin: 10 * time.Second,
	confirm: 3 * time.Second, write: time.Second, drain: 2 * time.Second,
}

const errNoSpeechd = errNoVoices("speech-dispatcher has no voice fazai can use. Install espeak-ng, or RHVoice for better ones")

var errNotInstalled = errors.New("speech-dispatcher isn't installed")

// speechd speaks through speech-dispatcher, which plays the sound itself.
type speechd struct {
	socket  func() string
	command func() (string, error) // the program to start
	running func(socket string) bool
	timing  timing

	starting chan struct{} // holds a token while the program starts
	conn     *ssip         // of speak and rest alone, which never overlap
}

func newPlayer() player {
	return &speechd{
		socket: func() string { return speechdSocket(os.Getenv("SPEECHD_ADDRESS"), runtimeDir()) },
		command: func() (string, error) {
			// SPEECHD_CMD is what speech-dispatcher's own library starts.
			name := os.Getenv("SPEECHD_CMD")
			if name == "" {
				name = "speech-dispatcher"
			}
			return exec.LookPath(name)
		},
		running:  daemonRuns,
		timing:   speechdTiming,
		starting: make(chan struct{}, 1),
	}
}

// runtimeDir is where GLib, and so speech-dispatcher, puts sockets.
func runtimeDir() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return d
	}
	d, _ := os.UserCacheDir()
	return d
}

// daemonRuns reports whether speech-dispatcher runs behind socket, without connecting: systemd may
// hold the socket, and would start it.
func daemonRuns(socket string) bool {
	pid, err := os.ReadFile(filepath.Join(filepath.Dir(socket), "pid", "speech-dispatcher.pid"))
	if err != nil {
		return false
	}
	name, err := os.ReadFile(filepath.Join("/proc", filepath.Base(strings.TrimSpace(string(pid))), "comm"))
	return err == nil && strings.HasPrefix(string(name), "speech-dispatch") // cut to 15 bytes
}

// status looks for the voices only when speech-dispatcher runs already; it must start nothing. A
// computer with speech-dispatcher but no voice shows that at the first line.
func (s *speechd) status(ctx context.Context) error {
	socket := s.socket()
	if s.running(socket) {
		if conn, err := s.dial(ctx, socket); err == nil {
			defer conn.Close()
			c := newSSIP(conn)
			defer c.within(ctx, s.timing.step)()
			if err := s.discover(c); err != nil {
				return lost(err)
			}
			if len(c.known) == 0 {
				return errNoSpeechd
			}
			return nil
		}
	}
	if _, err := s.command(); err == nil {
		return nil
	}
	if fi, err := os.Stat(socket); err == nil && fi.Mode()&os.ModeSocket != 0 {
		return nil // it runs outside of what fazai sees, as in a container
	}
	return errNotInstalled
}

func (s *speechd) voices(ctx context.Context) ([]candidate, int, error) {
	c, err := s.connect(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer c.conn.Close()
	defer c.within(ctx, s.timing.step)()
	if err := s.discover(c); err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, lost(err)
	}
	return c.known, c.hidden, nil
}

func (s *speechd) dial(ctx context.Context, socket string) (net.Conn, error) {
	return (&net.Dialer{Timeout: s.timing.step}).DialContext(ctx, "unix", socket)
}

// connect opens a connection and introduces fazai, starting speech-dispatcher when it doesn't run.
func (s *speechd) connect(ctx context.Context) (*ssip, error) {
	socket := s.socket()
	conn, err := s.dial(ctx, socket)
	if err != nil {
		if conn, err = s.start(ctx, socket); err != nil {
			return nil, err
		}
	}
	c := newSSIP(conn)
	defer c.within(ctx, s.timing.step)()
	for _, command := range []string{
		"SET SELF CLIENT_NAME fazai:fazai:voice",
		"SET SELF PRIORITY message",
		// Text is text, whatever speech-dispatcher's configuration says about this client.
		"SET SELF SSML_MODE off",
		"SET SELF NOTIFICATION BEGIN on",
		"SET SELF NOTIFICATION END on",
		"SET SELF NOTIFICATION CANCEL on",
	} {
		if _, err := c.ask(command); err != nil {
			conn.Close()
			return nil, lost(err)
		}
	}
	return c, nil
}

// start runs speech-dispatcher the way its own library does. It puts itself in the background once
// it listens, serves every program of the user, and ends by itself when the last one has left.
func (s *speechd) start(ctx context.Context, socket string) (net.Conn, error) {
	select {
	case s.starting <- struct{}{}:
		defer func() { <-s.starting }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Another call may have started it meanwhile.
	if conn, err := s.dial(ctx, socket); err == nil {
		return conn, nil
	}
	path, err := s.command()
	if err != nil {
		return nil, errNotInstalled
	}
	bound, cancel := context.WithTimeout(ctx, s.timing.start)
	defer cancel()
	cmd := exec.CommandContext(bound, path, "--spawn", "--communication-method", "unix_socket", "--socket-path", socket)
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Also after a failure: another program may have been first.
	conn, err := s.dial(ctx, socket)
	if err != nil {
		return nil, fmt.Errorf("speech-dispatcher didn't start: %w", cmp.Or(runErr, err))
	}
	return conn, nil
}

// discover asks every module for its voices, once per connection.
func (s *speechd) discover(c *ssip) error {
	if c.asked {
		return nil
	}
	byDefault := ""
	if b, err := c.ask("GET OUTPUT_MODULE"); err == nil && len(b.data) == 1 {
		byDefault = b.data[0]
	} else if err != nil && !isRefusal(err) {
		return err
	}
	b, err := c.ask("LIST OUTPUT_MODULES")
	if err != nil {
		if isRefusal(err) {
			return nil
		}
		return err
	}
	var all []speechdListing
	for _, module := range b.data {
		if !isModuleName(module) || len(all) == 50 {
			continue
		}
		rows, err := c.rows(module, "en", "pt")
		if err != nil {
			return err
		}
		if _, allowed := speechdModules[module]; !allowed && len(rows) == 0 {
			// Modules that compare languages letter by letter, as "en_GB". Not asked of the others:
			// all of eSpeak's voices are 15,000 lines, and speech-dispatcher logs each.
			if rows, err = c.rows(module, ""); err != nil {
				return err
			}
		}
		all = append(all, speechdListing{module: module, rows: rows})
	}
	c.known, c.hidden = speechdVoices(all, byDefault)
	c.asked = true
	return nil
}

func isRefusal(err error) bool {
	var r refusal
	return errors.As(err, &r)
}

func isModuleName(s string) bool {
	return s != "" && len(s) <= 64 && !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r >= utf8.RuneSelf
	})
}

// rows lists module's voices for each language, without doubles: some modules ignore the language.
// "" is every language. Altered voices are left out.
func (c *ssip) rows(module string, languages ...string) ([]speechdVoice, error) {
	if _, err := c.ask("SET SELF OUTPUT_MODULE " + module); err != nil {
		return nil, err
	}
	var out []speechdVoice
	seen := map[speechdVoice]bool{}
	for _, l := range languages {
		command := strings.TrimSpace("LIST SYNTHESIS_VOICES " + l)
		if l != "" && strings.HasPrefix(module, "espeak") {
			command += " none" // without its hundred variants of each voice
		}
		b, err := c.ask(command)
		if isRefusal(err) {
			continue // a module that can't list its voices
		}
		if err != nil {
			return nil, err
		}
		for _, row := range b.data {
			if v, ok := parseSpeechdVoice(row); ok && !v.altered() && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out, nil
}

func (s *speechd) speak(stop, kill context.Context, u speech.Utterance) error {
	for {
		again := s.conn != nil
		module, err := s.prepare(stop, u)
		if err == nil {
			return s.play(stop, kill, module, u.Text)
		}
		var none errNoVoices
		if errors.Is(err, speech.ErrNoVoice) || errors.As(err, &none) {
			return err // the connection is fine
		}
		s.rest()
		if stop.Err() != nil {
			return speech.ErrStopped // no text was sent
		}
		// A connection kept from an earlier line may be to a speech-dispatcher that has ended.
		if !again {
			return lost(err)
		}
	}
}

// prepare gets everything ready for the text, and returns the module that will speak it.
func (s *speechd) prepare(stop context.Context, u speech.Utterance) (string, error) {
	if s.conn == nil {
		c, err := s.connect(stop)
		if err != nil {
			return "", err
		}
		s.conn = c
	}
	c := s.conn
	defer c.within(stop, s.timing.step)()
	if err := s.discover(c); err != nil {
		return "", err
	}
	v, err := choose(c.known, u, errNoSpeechd)
	if err != nil {
		return "", err
	}
	module, name, _ := strings.Cut(v.ID, "/")
	// A module that crashed since it was asked has its lines spoken by another. That one doesn't
	// have this voice.
	rows, err := c.rows(module, language(v.Lang))
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(rows, func(r speechdVoice) bool { return r.name == name }) {
		return "", fmt.Errorf("the voice “%s” has stopped working in speech-dispatcher", name)
	}
	for _, command := range []string{
		// In this order: the language can change the module, and the module forgets the voice.
		"SET SELF LANGUAGE " + v.Lang,
		"SET SELF OUTPUT_MODULE " + module,
		"SET SELF SYNTHESIS_VOICE " + name,
		fmt.Sprintf("SET SELF RATE %d", speechdRate(module, speedOf(u))),
		fmt.Sprintf("SET SELF VOLUME %d", speechdVolume(volumeOf(u))),
		"SPEAK",
	} {
		if _, err := c.ask(command); err != nil {
			return "", err
		}
	}
	return module, stop.Err()
}

func (s *speechd) play(stop, kill context.Context, module, text string) error {
	cut, err := s.conn.play(stop, kill, speechdText(module, text), longest(text), s.timing)
	if err != nil {
		s.conn.leave(s.timing.drain)
		s.conn = nil
	}
	switch ended := err == nil || errors.Is(err, errOutOfStep); {
	case ended && cut:
		return speech.ErrStopped // by fazai, or by the user's own key for silence
	case ended:
		return nil
	case stop.Err() != nil:
		return errUnsure
	}
	return err
}

// rest closes the connection. A speech-dispatcher that fazai started then ends by itself.
func (s *speechd) rest() {
	if s.conn != nil {
		s.conn.conn.Close()
		s.conn = nil
	}
}
