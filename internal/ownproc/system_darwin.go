package ownproc

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nathabonfim59/fazai/internal/macsys"
)

var theSystem = system{lookup: lookup, mark: mark}

func lookup(pid int) (process, error) {
	p, err := macsys.Lookup(pid)
	if errors.Is(err, macsys.ErrNoProcess) || err == nil && p.Exiting {
		return process{}, errGone
	}
	if err != nil {
		return process{}, err
	}
	return process{start: uint64(p.Started.UnixMicro()), parent: p.Parent, group: p.Group}, nil
}

// mark reads the arguments and environment the process started with. macOS leaves the environment
// out for its own protected programs; their parents tell then.
func mark(pid int) (string, error) {
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", err
	}
	return markIn(data), nil
}

func now() uint64 { return uint64(time.Now().UnixMicro()) }
