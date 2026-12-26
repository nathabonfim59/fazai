package ownproc

import (
	"context"
	"errors"
	"testing"
	"time"
)

// procs is a pretend process table.
type procs map[int]struct {
	process
	mark string
	err  error // for its mark
}

func (ps procs) system() system {
	return system{self: 10,
		lookup: func(pid int) (process, error) {
			if p, ok := ps[pid]; ok {
				return p.process, nil
			}
			return process{}, errGone
		},
		mark: func(pid int) (string, error) { return ps[pid].mark, ps[pid].err }}
}

func running(pid int) *Command {
	c := &Command{id: "one", started: make(chan struct{})}
	c.Started(pid, nil)
	return c
}

func TestTrace(t *testing.T) {
	closed := errors.New("not yours to read")
	cmd := running(50)
	// 10 is fazai, 50 its command, 20 a terminal of the user's.
	ps := procs{
		10: {process: process{start: 5, parent: 2, group: 10}},
		2:  {process: process{start: 1, parent: 1, group: 2}},
		20: {process: process{start: 3, parent: 2, group: 20}},
		21: {process: process{start: 60, parent: 20, group: 21}},
		50: {process: process{start: 50, parent: 10, group: 50}},
		51: {process: process{start: 51, parent: 50, group: 50}},
		52: {process: process{start: 52, parent: 2, group: 50}},  // lost its parent
		53: {process: process{start: 53, parent: 51, group: 53}}, // setsid
		54: {process: process{start: 54, parent: 2, group: 54}, mark: "one"},
		55: {process: process{start: 55, parent: 2, group: 55}, mark: "older"},
		56: {process: process{start: 56, parent: 2, group: 56}, err: closed},
		57: {process: process{start: 57, parent: 58, group: 57}}, // 58 is newer: a reused number
		58: {process: process{start: 90, parent: 2, group: 58}, mark: "older"},
		11: {process: process{start: 40, parent: 10, group: 11}}, // the agent
		30: {process: process{start: 30, parent: 31, group: 30}},
		31: {process: process{start: 29, parent: 1, group: 31}, err: closed}, // a login program of root
	}
	for name, tc := range map[string]struct {
		pid  int
		live []*Command
		same func() bool
		want Origin
	}{
		"terminal":                      {21, []*Command{cmd}, nil, Origin{}},
		"under a closed login program":  {30, []*Command{cmd}, nil, Origin{}},
		"the agent":                     {11, []*Command{cmd}, nil, Origin{}},
		"the command":                   {50, []*Command{cmd}, nil, Origin{true, cmd}},
		"its child":                     {51, []*Command{cmd}, nil, Origin{true, cmd}},
		"by its group":                  {52, []*Command{cmd}, nil, Origin{true, cmd}},
		"by its parents":                {53, []*Command{cmd}, nil, Origin{true, cmd}},
		"by its mark":                   {54, []*Command{cmd}, nil, Origin{true, cmd}},
		"of a command that is over":     {54, nil, nil, Origin{Ours: true}},
		"of an earlier one":             {55, []*Command{cmd}, nil, Origin{Ours: true}},
		"can't be told":                 {56, []*Command{cmd}, nil, Origin{true, cmd}},
		"can't be told, nothing runs":   {56, nil, nil, Origin{}},
		"a parent's number used again":  {57, nil, nil, Origin{}},
		"gone":                          {99, nil, nil, Origin{Ours: true}},
		"no number":                     {0, []*Command{cmd}, nil, Origin{true, cmd}},
		"another took its number":       {21, nil, func() bool { return false }, Origin{Ours: true}},
		"started after it was accepted": {58, nil, nil, Origin{Ours: true}},
	} {
		got := trace(ps.system(), &table{live: tc.live}, Caller{PID: tc.pid, Accepted: 80, Same: tc.same}, time.Second)
		if got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestTraceInAJob(t *testing.T) {
	ps := procs{70: {process: process{start: 7}}, 71: {process: process{start: 8}}, 72: {process: process{start: 9}}}
	cmd := running(0)
	cmd.Started(70, func(pid int, start uint64) (bool, error) {
		if pid == 72 {
			return false, errors.New("access denied")
		}
		return pid == 70 && start == 7, nil
	})
	for pid, want := range map[int]Origin{70: {true, cmd}, 71: {}, 72: {true, cmd}} {
		if got := trace(ps.system(), &table{live: []*Command{cmd}}, Caller{PID: pid, Accepted: 80}, time.Second); got != want {
			t.Errorf("%d: %+v, want %+v", pid, got, want)
		}
	}
}

func TestTraceWaitsForAStartingCommand(t *testing.T) {
	ps := procs{50: {process: process{start: 50, parent: 1, group: 50}}}
	cmd := &Command{id: "one", started: make(chan struct{})}
	time.AfterFunc(20*time.Millisecond, func() { cmd.Started(50, nil) })
	got := trace(ps.system(), &table{live: []*Command{cmd}}, Caller{PID: 50, Accepted: 80}, 5*time.Second)
	if got != (Origin{true, cmd}) {
		t.Errorf("%+v", got)
	}
}

func TestCommandEnds(t *testing.T) {
	ctx, c := Begin(t.Context(), "A command", "")
	if From(ctx) != c || c.Context() != ctx {
		t.Fatal("the context doesn't carry the command")
	}
	if got := markIn([]byte("A=1\x00" + c.Env([]string{"B=2"})[1] + "\x00C=3\x00")); got != c.id {
		t.Errorf("mark = %q", got)
	}
	c.End()
	if c.Context() != nil || len(commands.all()) != 0 {
		t.Error("the command is still known")
	}
	if markIn([]byte("XFAZAI_COMMAND=1\x00")) != "" {
		t.Error("another variable was taken for the mark")
	}
}

func TestLimitStandsStillWhileHeld(t *testing.T) {
	ctx, c := Begin(t.Context(), "A command", "")
	defer c.End()
	lctx, cancel := Limit(ctx, 60*time.Millisecond)
	defer cancel()
	release := c.Hold()
	select {
	case <-lctx.Done():
		t.Fatal("it ended while held")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	release()
	select {
	case <-lctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("it never ended")
	}
	if !errors.Is(context.Cause(lctx), context.DeadlineExceeded) || ctx.Err() != nil {
		t.Errorf("cause %v, outer %v", context.Cause(lctx), ctx.Err())
	}
}

// While its programs are being stopped a command is still known, but nobody can be asked for it.
func TestKeptAfterItsEnd(t *testing.T) {
	ctx, c := Begin(context.Background(), "A command", "")
	c.Started(50, nil)
	release := From(ctx).Keep()
	c.End()
	ps := procs{51: {process: process{start: 51, parent: 1, group: 50}}}
	look := func() Origin { return trace(ps.system(), &commands, Caller{PID: 51, Accepted: 90}, time.Second) }
	if o := look(); !o.Ours || o.Command != c || c.Context() != nil {
		t.Errorf("kept: %+v, context %v", o, c.Context())
	}
	release()
	release()
	if o := look(); o.Ours || len(commands.all()) != 0 {
		t.Errorf("released: %+v", o)
	}
}

func TestOneMark(t *testing.T) {
	_, c := Begin(context.Background(), "A command", "")
	defer c.End()
	env := c.Env(c.Env([]string{"A=1", markName + "=old"}))
	if len(env) != 2 || env[0] != "A=1" || env[1] != markName+"="+c.id {
		t.Errorf("%q", env)
	}
}
