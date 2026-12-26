package ownproc

import (
	"errors"

	"golang.org/x/sys/windows"
)

// On Windows a command's job holds everything it starts, however it is started, and nothing may
// leave it. So neither parents nor marks are looked at.
var theSystem = system{lookup: lookup, mark: func(int) (string, error) { return "", nil }}

func lookup(pid int) (process, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return process{}, errGone
	}
	if err != nil {
		return process{}, err
	}
	defer windows.CloseHandle(h)
	if ev, err := windows.WaitForSingleObject(h, 0); err == nil && ev == windows.WAIT_OBJECT_0 {
		return process{}, errGone
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return process{}, err
	}
	return process{start: ticks(created)}, nil
}

func ticks(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }

func now() uint64 {
	var t windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&t)
	return ticks(t)
}
