package tools

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nathabonfim59/fazai/internal/macsys"
	"github.com/nathabonfim59/fazai/internal/proctree"
)

const (
	// markName is the variable a command's descendants are known by once their parent is gone.
	markName = "FAZAI_COMMAND"
	// watchEvery is how often the process table is read while a command runs.
	watchEvery = 50 * time.Millisecond
)

// runAll runs c and ends everything it started. macOS has no subreaper, so the descendants are
// followed in the process table; see proctree.Family for what that can miss.
func runAll(ctx context.Context, c Cmd, path string) (CmdResult, error) {
	mark := markName + "=" + rand.Text()
	c.Env = append(append([]string{}, c.Env...), mark)
	var f *follower
	return runGroup(ctx, c, path, groupHooks{
		started: func(cmd *exec.Cmd) { f = follow(cmd.Process.Pid, mark) },
		end:     func(settle bool) ([]string, error) { return f.end(settle) },
	})
}

type follower struct {
	mu     sync.Mutex
	family *proctree.Family
	quit   chan struct{}
	once   sync.Once
	err    error // the command itself could not be looked up
}

// follow watches the family of our unreaped child pid.
func follow(pid int, mark string) *follower {
	f := &follower{quit: make(chan struct{})}
	p, err := macsys.Lookup(pid)
	if err != nil {
		f.err = fmt.Errorf("look up the command: %w", err)
		return f
	}
	f.family = proctree.NewFamily(proctree.ID{PID: pid, Start: uint64(p.Started.UnixMicro())},
		func(pid int) bool { return macsys.HasEnv(pid, mark) })
	go func() {
		t := time.NewTicker(watchEvery)
		defer t.Stop()
		for {
			_, _ = f.running() // the next one may work, and the last one is reported
			select {
			case <-f.quit:
				return
			case <-t.C:
			}
		}
	}()
	return f
}

func (f *follower) running() ([]proctree.Proc, error) {
	table, err := macsys.List()
	if err != nil {
		return nil, err
	}
	procs := make([]proctree.Proc, 0, len(table))
	for _, p := range table {
		procs = append(procs, proctree.Proc{
			ID: proctree.ID{PID: p.PID, Start: uint64(p.Started.UnixMicro())}, Parent: p.Parent, Group: p.Group, Name: p.Name, Exiting: p.Exiting,
		})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.family.Observe(procs)
	return f.family.Running(), nil
}

// end ends the family. The caller keeps the command unreaped meanwhile.
func (f *follower) end(settle bool) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	defer f.once.Do(func() { close(f.quit) })
	limits := proctree.Defaults
	if !settle {
		limits.Settle = 0
	}
	ended, left, err := proctree.End(proctree.Ops{
		Running: f.running,
		Ask:     func(p proctree.Proc) error { return signalProc(p, syscall.SIGTERM) },
		Kill:    func(p proctree.Proc) error { return signalProc(p, syscall.SIGKILL) },
	}, limits)
	if len(left) > 0 {
		return ended, fmt.Errorf("still running: %s (%w)", strings.Join(left, ", "), errors.Join(err))
	}
	return ended, err
}

// signalProc signals p if it is still that very process. macOS has no descriptor for a process, so
// the look and the signal are two steps; pids are handed out in turn, so one is not used again
// between them.
func signalProc(p proctree.Proc, sig syscall.Signal) error {
	now, err := macsys.Lookup(p.PID)
	if errors.Is(err, macsys.ErrNoProcess) {
		return nil
	}
	if err != nil {
		return err
	}
	if uint64(now.Started.UnixMicro()) != p.Start || now.Exiting {
		return nil
	}
	if err := syscall.Kill(p.PID, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
