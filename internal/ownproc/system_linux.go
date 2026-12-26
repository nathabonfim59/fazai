package ownproc

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

var theSystem = system{lookup: lookup, mark: mark}

// lookup reads /proc/<pid>/stat. The program's name in it can hold anything, so the fields are
// counted from its closing parenthesis.
func lookup(pid int) (process, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ESRCH) {
		return process{}, errGone
	}
	if err != nil {
		return process{}, err
	}
	return parseStat(data)
}

func parseStat(data []byte) (process, error) {
	bad := errors.New("the process's status can't be read")
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return process{}, bad
	}
	f := bytes.Fields(data[i+1:]) // f[0] is field 3
	if len(f) < 20 {
		return process{}, bad
	}
	if s := string(f[0]); s == "Z" || s == "X" {
		return process{}, errGone
	}
	parent, err1 := strconv.Atoi(string(f[1]))
	group, err2 := strconv.Atoi(string(f[2]))
	start, err3 := strconv.ParseUint(string(f[19]), 10, 64)
	if errors.Join(err1, err2, err3) != nil {
		return process{}, bad
	}
	return process{start: start, parent: parent, group: group}, nil
}

func mark(pid int) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		return "", err
	}
	return markIn(data), nil
}

// now is in the unit of stat's start time, always 1/100 s since the start of the system.
func now() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return math.MaxUint64 // a pidfd, or nothing, tells then
	}
	return uint64(ts.Sec)*100 + uint64(ts.Nsec)/1e7
}
