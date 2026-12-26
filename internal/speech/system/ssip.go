//go:build linux

package system

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// SSIP is speech-dispatcher's protocol: one line per command, answered by a block of lines
// "249-data" that ends with "249 OK VOICE LIST SENT". Blocks with a code from 700 are events about
// a message, and may come before the answer to a command, but never inside it.

// Limits on what a server may send, well above what eSpeak's longest list needs.
const (
	maxSSIPLine  = 4096
	maxSSIPLines = 20000
	maxSSIPBytes = 2 << 20
)

var errGarbled = errors.New("speech-dispatcher sent something fazai can't read")

// block is one answer or event.
type block struct {
	code int
	data []string
	text string // of the last line
}

func (b block) event() bool { return b.code >= 700 }

// refusal is a command speech-dispatcher turned down.
type refusal struct {
	command string
	block
}

func (r refusal) Error() string {
	return fmt.Sprintf("speech-dispatcher refused %s: %d %s", r.command, r.code, plainText(r.text))
}

type ssip struct {
	conn net.Conn
	r    *bufio.Reader
	// The voices, once asked for; see speechd.discover.
	known  []candidate
	hidden int
	asked  bool
}

func newSSIP(conn net.Conn) *ssip {
	return &ssip{conn: conn, r: bufio.NewReaderSize(conn, maxSSIPLine)}
}

// read returns the next block.
func (c *ssip) read() (block, error) {
	var b block
	size := 0
	for n := 0; ; n++ {
		raw, err := c.r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return b, errGarbled
		}
		if err != nil {
			return b, err
		}
		line := strings.TrimRight(string(raw), "\r\n")
		if size += len(raw); size > maxSSIPBytes || n >= maxSSIPLines || len(line) < 4 {
			return b, errGarbled
		}
		code := 0
		for _, d := range []byte(line[:3]) {
			if d < '0' || d > '9' {
				return b, errGarbled
			}
			code = code*10 + int(d-'0')
		}
		if n > 0 && code != b.code {
			return b, errGarbled
		}
		b.code = code
		switch line[3] {
		case '-':
			b.data = append(b.data, line[4:])
		case ' ':
			b.text = line[4:]
			return b, nil
		default:
			return b, errGarbled
		}
	}
}

// ask sends a command and returns its answer, passing over events of earlier lines.
func (c *ssip) ask(command string) (block, error) {
	if strings.ContainsFunc(command, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return block{}, errors.New("a speech-dispatcher command holds a control character")
	}
	if _, err := io.WriteString(c.conn, command+"\r\n"); err != nil {
		return block{}, err
	}
	for range 1000 {
		b, err := c.read()
		if err != nil {
			return b, err
		}
		if b.event() {
			continue
		}
		if b.code < 200 || b.code > 299 {
			return b, refusal{command: command, block: b}
		}
		return b, nil
	}
	return block{}, errGarbled
}

// within bounds the exchanges until the returned function is called, by d and by ctx. After ctx
// ends the connection is of no more use.
func (c *ssip) within(ctx context.Context, d time.Duration) func() {
	c.conn.SetDeadline(time.Now().Add(d))
	unhook := onEnd(ctx, func() { c.conn.SetDeadline(time.Unix(1, 0)) })
	return func() {
		if !unhook() {
			c.conn.SetDeadline(time.Time{})
		}
	}
}

// onEnd runs f when ctx ends. The returned function calls that off, or waits until f has returned,
// and reports whether f ran.
func onEnd(ctx context.Context, f func()) func() bool {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(done); f() })
	return sync.OnceValue(func() bool {
		if stop() {
			return false
		}
		<-done
		return true
	})
}

// leave closes a connection whose last command may still be unread. speech-dispatcher goes on
// speaking for a client that is gone, and drops the commands it hasn't read when an answer can't be
// delivered. So the end is announced first, and answers are taken until the server closes too.
func (c *ssip) leave(d time.Duration) {
	if u, ok := c.conn.(*net.UnixConn); ok {
		u.CloseWrite()
	}
	c.conn.SetReadDeadline(time.Now().Add(d))
	go func() {
		defer c.conn.Close()
		io.Copy(io.Discard, io.LimitReader(c.conn, maxSSIPBytes))
	}()
}

// playback is one message between its text and its end.
type playback struct {
	c       *ssip
	timing  timing
	mu      sync.Mutex
	stopped bool // CANCEL was sent, and its deadline holds
	killed  bool
	cancels int
}

// wait sets how long the next event may take, unless the line is being stopped.
func (p *playback) wait(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.stopped && !p.killed {
		p.c.conn.SetReadDeadline(time.Now().Add(d))
	}
}

// cancel tells speech-dispatcher to silence this client. It may be called more than once.
func (p *playback) cancel() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.stopped && !p.killed {
		p.c.conn.SetReadDeadline(time.Now().Add(p.timing.confirm))
	}
	p.stopped = true
	p.c.conn.SetWriteDeadline(time.Now().Add(p.timing.write))
	if _, err := io.WriteString(p.c.conn, "CANCEL SELF\r\n"); err == nil {
		p.cancels++
	}
}

func (p *playback) kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.killed = true
	p.c.conn.SetReadDeadline(time.Unix(1, 0))
}

func (p *playback) owed() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancels
}

// maxCancels is how often a message that begins after it was cancelled is cancelled again.
const maxCancels = 5

// maxEvents bounds the events of one message: it begins, ends, and may be paused in between.
const maxEvents = 200

// play sends text, already escaped, after SPEAK was accepted, and follows the message to its end.
// It returns whether the message was cut off. After an error the connection is of no more use, and
// the caller must leave it.
func (c *ssip) play(stop, kill context.Context, text string, limit time.Duration, t timing) (cut bool, err error) {
	p := &playback{c: c, timing: t}
	c.conn.SetWriteDeadline(time.Now().Add(t.step))
	p.wait(t.step)
	if _, err := io.WriteString(c.conn, text+"\r\n.\r\n"); err != nil {
		return false, err
	}
	// Only now: the cancel would be read as text before.
	unhookKill := onEnd(kill, p.kill)
	defer unhookKill()
	unhookStop := onEnd(stop, p.cancel)
	defer func() {
		unhookStop()
		if err != nil && p.owed() == 0 {
			p.cancel() // whatever went wrong, nothing may go on speaking
		}
	}()

	id, begun, answers := "", false, 0
	var early []block
	over := false
	follow := func(e block) {
		if len(e.data) == 0 || e.data[0] != id {
			return
		}
		switch e.code {
		case 701:
			if begun = true; p.owed() == 0 {
				p.wait(limit)
			} else if p.owed() < maxCancels {
				// It was between the queue and the synthesizer when CANCEL came, and slipped through.
				p.cancel()
			}
		case 702, 703:
			over, cut = true, e.code == 703
		}
	}
	for events := 0; !over; {
		b, err := c.read()
		if err != nil {
			return false, playError(err, begun)
		}
		switch {
		case b.event():
			if events++; events > maxEvents {
				return false, errGarbled
			}
			if id == "" {
				early = append(early, b) // can overtake the answer that names the message
			} else {
				follow(b)
			}
		case id == "":
			if b.code != 225 || len(b.data) != 1 || b.data[0] == "" {
				return false, refusal{command: "the text", block: b}
			}
			id = b.data[0]
			p.wait(t.begin)
			for _, e := range early {
				follow(e)
			}
		default:
			if answers++; answers > p.owed() {
				return false, errGarbled
			}
		}
	}
	// Take the answers to every cancel, so that the next command doesn't find them.
	unhookStop()
	p.mu.Lock()
	if !p.stopped {
		c.conn.SetReadDeadline(time.Now().Add(t.confirm))
	}
	p.mu.Unlock()
	for events := 0; answers < p.owed(); {
		b, err := c.read()
		if err != nil || events > maxEvents {
			return cut, errOutOfStep
		}
		if b.event() {
			events++
		} else {
			answers++
		}
	}
	unhookKill()
	c.conn.SetDeadline(time.Time{})
	return cut, nil
}

// errOutOfStep follows a message that has surely ended, on a connection that can't be used again.
var errOutOfStep = errors.New("speech-dispatcher left a command unanswered")

func playError(err error, begun bool) error {
	switch {
	case !isTimeout(err):
		return lost(err)
	case !begun:
		return errors.New("speech-dispatcher didn't play the line")
	}
	return errors.New("speech-dispatcher stopped answering")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// lost puts a broken connection in words, and leaves every other error as it is.
func lost(err error) error {
	var ne net.Error
	switch {
	case isTimeout(err):
		return errors.New("speech-dispatcher isn't answering")
	case errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed):
		return errors.New("speech-dispatcher went away")
	}
	return err
}
