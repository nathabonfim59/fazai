package proctree

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// KeeperName is argv[0] of a keeper, which runs one command: the small program of that name
// (cmd/fazai-keeper), or else fazai's own binary.
//
// A keeper is a child subreaper: whatever the command starts is handed to the keeper when its
// parent ends, also from a session of its own, so every process below the keeper comes from the
// command and none can leave. When the command exits, is stopped or fazai itself dies, the keeper
// ends them all and then exits.
//
// Its arguments are Protocol, the program's path and argv. Its environment, folder, stdin, stdout and
// stderr are the command's. On ControlFD one byte starts the command and the end of the file
// stops it; a Report goes to ReportFD.
const KeeperName = "fazai-keeper"

// Protocol changes with the arguments, the descriptors or the Report: an update can replace the
// keeper's file while an older fazai runs.
const Protocol = "1"

const (
	ControlFD = 3
	ReportFD  = 4
)

// Report is what a keeper says once nothing of the command runs any more.
type Report struct {
	Refused bool     `json:",omitempty"` // it speaks another Protocol and started nothing
	Errno   int      `json:",omitempty"` // why the program could not be started
	Exit    int      // -1 when a signal ended the command
	Stopped bool     `json:",omitempty"` // it was stopped before it exited
	Ended   []string `json:",omitempty"` // what still ran when the command exited
	Left    []string `json:",omitempty"` // what could not be ended
	Err     string   `json:",omitempty"`
}

// Every binary that can start a keeper is one, tests included, so there always is one.
func init() {
	if len(os.Args) > 0 && os.Args[0] == KeeperName {
		os.Exit(keep(os.Args[1:]))
	}
}

func keep(args []string) int {
	// Pdeathsig follows the thread that started the command.
	runtime.LockOSThread()
	if len(args) < 3 {
		return 2
	}
	unix.CloseOnExec(ControlFD)
	unix.CloseOnExec(ReportFD)
	control, out := os.NewFile(ControlFD, "control"), os.NewFile(ReportFD, "report")
	if control == nil || out == nil {
		return 2
	}
	say := func(r Report) int {
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		return 0
	}
	if args[0] != Protocol {
		return say(Report{Refused: true})
	}
	args = args[1:]
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return say(Report{Exit: -1, Err: "become a subreaper: " + err.Error()})
	}
	stop := make(chan struct{})
	if n, _ := control.Read(make([]byte, 1)); n != 1 {
		return 0 // nobody wants the command any more
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, unix.SIGTERM, unix.SIGINT, unix.SIGHUP)
	leader, err := syscall.ForkExec(args[0], args[1:], &syscall.ProcAttr{
		Env: os.Environ(), Files: []uintptr{0, 1, 2},
		// A group of its own, so "kill 0" in a script doesn't reach the keeper.
		Sys: &syscall.SysProcAttr{Setpgid: true, Pdeathsig: unix.SIGKILL},
	})
	if err != nil {
		var no syscall.Errno
		errors.As(err, &no)
		return say(Report{Exit: -1, Errno: int(no), Err: err.Error()})
	}
	// The command's pipes must close with the command, not with the keeper.
	if null, err := unix.Open("/dev/null", unix.O_RDWR|unix.O_CLOEXEC, 0); err == nil {
		for fd := range 3 {
			_ = unix.Dup3(null, fd, 0)
		}
	}
	go func() {
		_, _ = control.Read(make([]byte, 1))
		close(stop)
	}()
	exited := make(chan int, 1)
	go reap(leader, exited)

	var r Report
	limits := Defaults
	select {
	case r.Exit = <-exited:
	case <-stop:
		r.Stopped = true
	case <-quit:
		r.Stopped = true
	}
	if r.Stopped {
		r.Exit, limits.Settle = -1, 0
	}
	ended, left, err := End(Ops{
		Running: func() ([]Proc, error) { return below(os.Getpid()) },
		Ask:     func(p Proc) error { return send(p, unix.SIGTERM) },
		Kill:    func(p Proc) error { return send(p, unix.SIGKILL) },
	}, limits)
	if !r.Stopped {
		r.Ended = ended
	}
	r.Left = left
	if err != nil {
		r.Err = err.Error()
	}
	return say(r)
}

// reap collects every process that ends under the keeper and tells how the leader did.
func reap(leader int, exited chan<- int) {
	for {
		var st syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &st, 0, nil)
		switch {
		case err == syscall.EINTR:
		case err != nil:
			return // no children: nothing can come back
		case pid == leader:
			code := -1
			if st.Exited() {
				code = st.ExitStatus()
			}
			exited <- code
		}
	}
}

// send signals exactly p. The descriptor is opened before p is looked at again, so it can only
// name p when p is still there afterwards.
func send(p Proc, sig unix.Signal) error {
	fd, err := unix.PidfdOpen(p.PID, 0)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open process %d: %w", p.PID, err)
	}
	defer unix.Close(fd)
	if now, ok := read(p.PID); !ok || now.ID != p.ID {
		return nil
	}
	if err := unix.PidfdSendSignal(fd, sig, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("signal %s: %w", plain(p.Name), err)
	}
	return nil
}

// below lists the running descendants of root.
func below(root int) ([]Proc, error) {
	dir, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return nil, err
	}
	children := map[int][]Proc{}
	for _, n := range names {
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		if p, ok := read(pid); ok {
			children[p.Parent] = append(children[p.Parent], p)
		}
	}
	var out []Proc
	// seen guards against a loop, which entries read at different moments could form.
	seen := map[int]bool{root: true}
	for next := []int{root}; len(next) > 0; next = next[1:] {
		for _, p := range children[next[0]] {
			if seen[p.PID] {
				continue
			}
			seen[p.PID] = true
			next = append(next, p.PID)
			if !p.Exiting {
				out = append(out, p)
			}
		}
	}
	for i := range out {
		out[i].Name = fullName(out[i])
	}
	return out, nil
}

func read(pid int) (Proc, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return Proc{}, false
	}
	return parseStat(pid, string(b))
}

// parseStat reads /proc/<pid>/stat, see proc_pid_stat(5). The name may hold any character, also
// parentheses, so the fields are counted from the last one.
func parseStat(pid int, s string) (Proc, bool) {
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return Proc{}, false
	}
	f := strings.Fields(s[end+1:]) // f[0] is field 3
	if len(f) < 20 {
		return Proc{}, false
	}
	parent, err1 := strconv.Atoi(f[1])
	group, err2 := strconv.Atoi(f[2])
	threads, err3 := strconv.Atoi(f[17])
	start, err4 := strconv.ParseUint(f[19], 10, 64)
	if errors.Join(err1, err2, err3, err4) != nil {
		return Proc{}, false
	}
	return Proc{
		ID: ID{pid, start}, Parent: parent, Group: group, Name: s[open+1 : end],
		// A zombie whose other threads still run is alive.
		Exiting: f[0] == "X" || f[0] == "Z" && threads <= 1,
	}, true
}

// fullName undoes the kernel's cut after 15 characters.
func fullName(p Proc) string {
	if len(p.Name) < 15 {
		return p.Name
	}
	if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", p.PID)); err == nil {
		if b := strings.TrimSuffix(filepath.Base(exe), " (deleted)"); strings.HasPrefix(b, p.Name) {
			return b
		}
	}
	return p.Name
}
