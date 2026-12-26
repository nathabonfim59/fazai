package autostart

import (
	"context"
	"fmt"
	"strings"
)

// The Run key of the user on Windows. Task Manager keeps its own switch for each entry beside it.

// runValue is the name of fazai's entry.
const runValue = "fazai"

// runRegistry is what the Run key takes of Windows. A missing value is ok false.
type runRegistry interface {
	command() (cmd string, ok bool, err error)
	setCommand(cmd string) error
	deleteCommand() error
	// approved is the entry's switch in Task Manager, a missing one being nil.
	approved() ([]byte, error)
	deleteApproved() error
	// shortcuts lists the enabled shortcuts in the Startup folder that start fazai, by path.
	shortcuts() ([]string, error)
}

// runKey is the Host of Windows.
type runKey struct {
	reg runRegistry
	exe string
}

// line is fazai's command. Windows file names have no quotes in them.
func (r *runKey) line() string { return `"` + r.exe + `" daemon` }

// wrote reports whether a command is one fazai writes, and for which file. This very copy may have any
// name.
func (r *runKey) wrote(cmd string) (exe string, ok bool) {
	if strings.EqualFold(cmd, r.line()) {
		return r.exe, true
	}
	return startsFazai(cmd)
}

// startsFazai reports whether a command is one fazai writes, for this copy or another.
func startsFazai(cmd string) (exe string, ok bool) {
	rest, quoted := strings.CutPrefix(cmd, `"`)
	exe, args, closed := strings.Cut(rest, `"`)
	if !quoted || !closed || args != " daemon" {
		return "", false
	}
	return exe, strings.EqualFold(exe[strings.LastIndexAny(exe, `\/`)+1:], "fazai.exe")
}

// switchedOff reads Task Manager's bytes: the lowest bit of the first is off.
func switchedOff(b []byte) bool { return len(b) > 0 && b[0]&1 != 0 }

func (r *runKey) State(context.Context) (State, error) {
	cmd, there, err := r.reg.command()
	if err != nil {
		return State{}, fmt.Errorf("autostart: read the Run key: %w", err)
	}
	if there {
		b, err := r.reg.approved()
		if err != nil {
			return State{}, fmt.Errorf("autostart: read the Startup apps: %w", err)
		}
		exe, own := r.wrote(cmd)
		switch {
		case !own:
			return State{On: !switchedOff(b), Reason: Elsewhere, Detail: cmd}, nil
		case switchedOff(b): // the Startup folder may still start it
		case !strings.EqualFold(cmd, r.line()):
			return State{On: true, Reason: OtherCopy, Detail: exe}, nil
		default:
			return State{On: true}, nil
		}
	}
	links, err := r.reg.shortcuts()
	if err != nil {
		return State{}, fmt.Errorf("autostart: read the Startup folder: %w", err)
	}
	if len(links) > 0 {
		return State{On: true, Reason: Elsewhere, Detail: links[0]}, nil
	}
	return State{}, nil
}

func (r *runKey) Set(_ context.Context, on bool) error {
	cmd, there, err := r.reg.command()
	if err != nil {
		return fmt.Errorf("autostart: read the Run key: %w", err)
	}
	if there {
		if _, own := r.wrote(cmd); !own {
			return fmt.Errorf("%w: %s", ErrElsewhere, cmd)
		}
	}
	if on {
		if err := r.reg.setCommand(r.line()); err != nil {
			return fmt.Errorf("autostart: write the Run key: %w", err)
		}
	} else if there {
		if err := r.reg.deleteCommand(); err != nil {
			return fmt.Errorf("autostart: write the Run key: %w", err)
		}
	}
	if there || on { // a switch left from before would turn a new entry off
		if err := r.reg.deleteApproved(); err != nil {
			return fmt.Errorf("autostart: write the Startup apps: %w", err)
		}
	}
	return nil
}
