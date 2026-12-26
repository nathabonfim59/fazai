// Package ownproc is the one place that knows the commands fazai started for a request, a
// run_command or a plugin's, and tells whether some process belongs to one of them. The daemon's
// socket asks it, so that a command can't quietly give itself lasting rights.
//
// The rules are the same on every system. What a system answers differs: Linux and macOS say who a
// process's parent is, in which group it runs and what its environment was, and Windows whether it
// is in the command's Job Object.
package ownproc

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nathabonfim59/fazai/internal/proctree"
)

// markName is an environment variable every command gets. Its children inherit it, so a process
// that left the command's group and lost its parent is still known. A program can take it out: it
// catches what forgets about fazai, not what hides from it.
const markName = proctree.MarkName

// Command is one command that is running.
type Command struct {
	Name   string // for people: "A command", or `A command of "Notes"`
	Plugin string // the id of the plugin that runs it, or ""

	ctx     context.Context
	id      string
	started chan struct{} // closed once bound to a process, or over
	once    sync.Once

	mu    sync.Mutex
	pid   int                                       // its first process, and its group; 0 when there is none
	has   func(pid int, start uint64) (bool, error) // Windows: whether a process is in its job
	over  bool                                      // the request is done with it
	kept  int                                       // Keep
	holds int
	clock func(held bool) // stops and starts its time limit
}

type table struct {
	mu   sync.Mutex
	live []*Command // the newest last
}

var commands table

type commandKey struct{}

// Begin says that a command is about to start. Run it with the context returned, which must be the
// request's: a question about what the command wants goes through it. Call End when it is over.
func Begin(ctx context.Context, name, plugin string) (context.Context, *Command) {
	c := &Command{Name: name, Plugin: plugin, id: rand.Text(), started: make(chan struct{})}
	c.ctx = context.WithValue(ctx, commandKey{}, c)
	commands.mu.Lock()
	commands.live = append(commands.live, c)
	commands.mu.Unlock()
	return c.ctx, c
}

// From is the command that ctx runs, or nil. Every method works on nil.
func From(ctx context.Context) *Command {
	c, _ := ctx.Value(commandKey{}).(*Command)
	return c
}

// Env is env with the command's mark, and no other.
func (c *Command) Env(env []string) []string {
	if c == nil {
		return env
	}
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, markName+"=") })
	return append(env, markName+"="+c.id)
}

// Started ties the command to its first process. has is nil where groups and parents tell.
func (c *Command) Started(pid int, has func(pid int, start uint64) (bool, error)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.pid, c.has = pid, has
	c.mu.Unlock()
	c.once.Do(func() { close(c.started) })
}

// Exited says that the first process is about to be collected: its number may then be another's.
func (c *Command) Exited() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.pid, c.has = 0, nil
	c.mu.Unlock()
}

// End says that the request is done with the command: nobody can be asked for it any more. It is
// forgotten then, or once the last Keep is released.
func (c *Command) End() {
	c.mu.Lock()
	c.over = true
	c.mu.Unlock()
	c.once.Do(func() { close(c.started) })
	c.forget()
}

// Keep makes the command known until release is called, also after End: for programs of it that are
// still being stopped.
func (c *Command) Keep() (release func()) {
	if c == nil {
		return func() {}
	}
	c.mu.Lock()
	c.kept++
	c.mu.Unlock()
	return sync.OnceFunc(func() {
		c.mu.Lock()
		c.kept--
		c.mu.Unlock()
		c.forget()
	})
}

func (c *Command) forget() {
	c.mu.Lock()
	still := !c.over || c.kept > 0
	c.mu.Unlock()
	if still {
		return
	}
	c.Exited()
	commands.mu.Lock()
	commands.live = slices.DeleteFunc(commands.live, func(o *Command) bool { return o == c })
	commands.mu.Unlock()
}

// Context is that of the request the command runs for; nil once the command is over.
func (c *Command) Context() context.Context {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.over {
		return nil
	}
	return c.ctx
}

// limited is a context whose deadline moves.
type limited struct {
	context.Context
	c    *Command
	d    time.Duration // what is left, as of from
	from time.Time     // zero while it stands still
	t    *time.Timer
}

// Deadline is when the time would be up if nothing stopped the clock any more.
func (l *limited) Deadline() (time.Time, bool) {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	if l.from.IsZero() {
		return time.Now().Add(l.d), true
	}
	return l.from.Add(l.d), true
}

// hold stops or starts the clock. Call it with the command's lock.
func (l *limited) hold(on bool) {
	switch {
	case !on && l.from.IsZero():
		l.from = time.Now()
		l.t.Reset(l.d)
	case on && !l.from.IsZero() && l.t.Stop():
		l.d -= time.Since(l.from)
		l.from = time.Time{}
	}
}

// Limit is context.WithTimeout for the command's run, except that the time stands still while the
// user is being asked something for it. context.Cause then tells context.DeadlineExceeded.
func Limit(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	c := From(ctx)
	if c == nil {
		return context.WithTimeout(ctx, d)
	}
	lctx, cancel := context.WithCancelCause(ctx)
	l := &limited{Context: lctx, c: c, d: d, from: time.Now()}
	c.mu.Lock()
	l.t = time.AfterFunc(d, func() { cancel(context.DeadlineExceeded) })
	c.clock = l.hold
	l.hold(c.holds > 0)
	c.mu.Unlock()
	return l, func() {
		c.mu.Lock()
		c.clock = nil
		c.mu.Unlock()
		l.t.Stop()
		cancel(context.Canceled)
	}
}

// Hold stops the command's time limit until release is called.
func (c *Command) Hold() (release func()) {
	if c == nil {
		return func() {}
	}
	change := func(by int) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.holds += by
		if c.clock != nil {
			c.clock(c.holds > 0)
		}
	}
	change(1)
	return sync.OnceFunc(func() { change(-1) })
}

func (t *table) all() []*Command {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.live)
}

// holdsProcess reports whether the process is the command's by what the system keeps about it.
func (c *Command) holdsProcess(pid int, p process) (bool, error) {
	c.mu.Lock()
	first, has := c.pid, c.has
	c.mu.Unlock()
	if has != nil {
		return has(pid, p.start)
	}
	return first > 0 && (pid == first || p.group == first), nil
}

// markIn finds the mark in a block of strings that end in NUL.
func markIn(block []byte) string {
	_, after, ok := strings.Cut("\x00"+string(block), "\x00"+markName+"=")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(after, "\x00")
	if id == "" {
		return "empty"
	}
	return id
}
