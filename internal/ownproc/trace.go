package ownproc

import (
	"errors"
	"os"
	"time"
)

const (
	// startWait bounds the wait for a command that is being started: a caller can be its child
	// before fazai knows its first process.
	startWait = 2 * time.Second
	maxDepth  = 128 // parents looked at
)

// errGone means there is no such process, or it has exited.
var errGone = errors.New("the process is gone")

// process is what the system knows about one. start only compares with other values of the same
// system.
type process struct {
	start  uint64
	parent int // 0 where parents aren't needed
	group  int
}

// system is what differs between systems (system_*.go).
type system struct {
	self   int
	lookup func(pid int) (process, error)
	mark   func(pid int) (string, error) // the mark in its environment, or ""
}

// Caller is a process at the other end of a connection, as the kernel named it.
type Caller struct {
	PID int
	// Accepted is Now() taken after the connection was accepted. A process that started later has
	// the number of the one that connected, which is gone.
	Accepted uint64
	// Same reports whether PID is still the process that connected; nil when the kernel can't say.
	Same func() bool
}

// Origin is whose a request is. The zero value is the user's.
type Origin struct {
	// Ours is set for a process of a command of fazai's. It is also set when that can't be ruled
	// out: the caller already exited, or it can't be told while a command runs.
	Ours    bool
	Command *Command // which one; nil when it is over or can't be told
}

// Trace finds out whose a caller is. Do it as soon as it connected.
func Trace(c Caller) Origin { return trace(theSystem, &commands, c, startWait) }

func trace(sys system, t *table, caller Caller, wait time.Duration) Origin {
	live := t.all()
	limit := time.NewTimer(wait)
	defer limit.Stop()
	for _, c := range live {
		select {
		case <-c.started:
			continue
		case <-limit.C:
		}
		break
	}
	id, cmd, err := membership(sys, live, caller)
	if caller.Same != nil && !caller.Same() {
		err = errGone // what was read may be another's
	}
	switch {
	case errors.Is(err, errGone):
		return Origin{Ours: true}
	case cmd != nil:
		return Origin{Ours: true, Command: cmd}
	case id != "":
		return Origin{Ours: true} // of a command that is over
	case err != nil && len(live) > 0:
		return Origin{Ours: true, Command: live[len(live)-1]}
	}
	return Origin{}
}

// membership goes from the caller up through its parents. It returns the command found, or only
// the mark of one that is over. An error means that it couldn't look everywhere.
func membership(sys system, live []*Command, caller Caller) (id string, cmd *Command, err error) {
	pid := caller.PID
	if pid <= 0 {
		return "", nil, errors.New("the system didn't say which process called")
	}
	p, err := sys.lookup(pid)
	if err != nil {
		return "", nil, err
	}
	if p.start > caller.Accepted {
		return "", nil, errGone
	}
	var unsure error
	for range maxDepth {
		if pid == sys.self {
			// Every parent was seen and none is a command's, as for the agent and its tools.
			return "", nil, nil
		}
		for _, c := range live {
			switch in, err := c.holdsProcess(pid, p); {
			case in:
				return c.id, c, nil
			case err != nil:
				unsure = err
			}
		}
		switch mark, err := sys.mark(pid); {
		case mark != "":
			for _, c := range live {
				if c.id == mark {
					return mark, c, nil
				}
			}
			return mark, nil, nil
		case err != nil && pid == caller.PID:
			// A parent's may well be closed to us: a login shell's is root's.
			unsure = err
		}
		if p.parent <= 1 {
			return "", nil, unsure
		}
		up, err := sys.lookup(p.parent)
		if err != nil || up.start > p.start {
			// The parent exited meanwhile, and its number may be another's. The process has a new
			// parent then.
			again, err := sys.lookup(pid)
			if err != nil || again.start != p.start || again.parent == p.parent {
				return "", nil, errors.New("its parents can't be read")
			}
			p = again
			continue
		}
		pid, p = p.parent, up
	}
	return "", nil, errors.New("it has too many parents")
}

// Now is the time as the start of a process is given.
func Now() uint64 { return now() }

func init() { theSystem.self = os.Getpid() }
