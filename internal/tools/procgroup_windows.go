package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ownproc"
	"github.com/nathabonfim59/fazai/internal/proctree"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// errShellProgram refuses a shell started any other way than with an approved command.
var errShellProgram = errors.New("cmd.exe and PowerShell run only approved commands")

// jobDrain waits for a command's job to hold no running process (winsys.Job.Drain).
type jobDrain func(*winsys.Process) (drained bool, err error)

// drainJob is the production jobDrain.
func drainJob(p *winsys.Process) (bool, error) { return p.Job().Drain() }

// runProcess is execRunner's Windows half. The process-group guarantee is a Job Object:
// winsys.Start creates the command suspended, puts it in a job of its own and only then resumes
// it, so nothing it starts ever runs outside that job. A timeout, a cancel and (with ReapGroup)
// the command's own exit terminate the job. A Contained job also ends whatever is left in it
// once the command is reaped, so on Windows no descendant of a managed command outlives it; a
// Detached one (Lifetime) leaves a launched program running.
//
// TerminateJobObject is asynchronous: a process it ended may still hold its working directory and
// files for a moment. Before Run returns, a Contained job, and a Detached one that was terminated,
// is drained (seen empty, survivors terminated again, bounded), so a caller may remove the
// directory the command ran in at once. A job that does not empty is a GroupKillError.
//
// Waiting and terminating go through handles fazai holds (the leader's and the job's), never a
// pid, so a reused pid can never be reached. The mutex still orders the context watcher against
// the reap, as on POSIX, so the outcome (killed or exited) is decided once.
func runProcess(ctx context.Context, c Cmd) (CmdResult, error) {
	return runProcessWithDrain(ctx, c, drainJob)
}

// runProcessWithDrain is runProcess with the drain passed in, so failure tests inject their own
// without touching shared state.
func runProcessWithDrain(ctx context.Context, c Cmd, drain jobDrain) (CmdResult, error) {
	path, args, cmdLine, err := resolveProgram(c.Argv, c.Env)
	if err != nil {
		return CmdResult{}, fmt.Errorf("start %s: %w", c.Argv[0], err)
	}
	// A literal Cmd, not exec.Command: Path is already resolved and absolute, and exec.Command
	// would try the daemon's PATHEXT on it.
	cmd := &exec.Cmd{Path: path, Args: args, Dir: c.Dir}
	// A nil Env would inherit the daemon's environment: always pass a non-nil one.
	own := ownproc.From(ctx)
	cmd.Env = own.Env(append([]string{}, c.Env...))
	// No console window of its own: the daemon has none to share, and a flashing window would
	// steal focus from what the agent is working on.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, CmdLine: cmdLine}
	cmd.WaitDelay = drainDelay
	var stdout, stderr limitBuffer
	if c.Lifetime != Detached {
		// Detached commands may leave a long-lived program behind that inherited our handles:
		// they get the NUL device instead of pipes and report only their exit.
		stdout.max, stderr.max = c.MaxOutput, c.MaxOutput
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	if len(c.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	mode := winsys.Contained
	if c.Lifetime == Detached {
		mode = winsys.Detached
	}
	// Resolution reads the disk and may have taken a while: a ctx that ended meanwhile must not
	// still start the command.
	if err := ctx.Err(); err != nil {
		return CmdResult{}, err
	}
	// On failure Start has already killed and reaped anything it created.
	proc, err := winsys.Start(cmd, mode)
	if err != nil {
		return CmdResult{}, fmt.Errorf("start %s: %w", c.Argv[0], err)
	}
	own.Started(proc.Pid(), proc.Job().Has)

	var (
		mu       sync.Mutex // orders job termination against the reap
		reaping  bool
		ctxKill  bool    // the job was terminated because ctx ended
		killErrs []error // terminations that failed
		watchEnd = make(chan struct{})
		watchWG  sync.WaitGroup
	)
	watchWG.Add(1)
	go func() {
		defer watchWG.Done()
		select {
		case <-ctx.Done():
			mu.Lock()
			if !reaping {
				ctxKill = true
				if err := terminateJob(cmd, proc); err != nil {
					killErrs = append(killErrs, err)
				}
			}
			mu.Unlock()
		case <-watchEnd:
		}
	}()

	werr := proc.WaitExit()
	var ended []string
	if werr == nil && c.Lifetime == ReapAll {
		ended = leftovers(proc.Job())
	}
	mu.Lock()
	if werr == nil && (c.Lifetime == ReapGroup || c.Lifetime == ReapAll) {
		// Stragglers ("start /b ...") must not outlive the command or hold the output open.
		if err := terminateJob(cmd, proc); err != nil {
			killErrs = append(killErrs, err)
		}
	}
	reaping = true
	own.Exited()
	killed := ctxKill
	mu.Unlock()
	if werr != nil {
		// The leader's exit could not be observed: end the whole job so the reap cannot hang.
		if err := terminateJob(cmd, proc); err != nil {
			killErrs = append(killErrs, err)
		}
	}
	exitErr := cmd.Wait()
	close(watchEnd)
	watchWG.Wait()
	// The watcher has stopped: killed and werr say whether anything terminated the job. A
	// Detached command that simply exited keeps what it launched, so it is not drained.
	if mode == winsys.Contained || killed || werr != nil {
		drained, err := drain(proc)
		switch {
		case err != nil:
			killErrs = append(killErrs, fmt.Errorf("end the processes of %s: %w", c.Argv[0], err))
		case !drained:
			killErrs = append(killErrs, fmt.Errorf("end the processes of %s: %w", c.Argv[0], winsys.ErrJobNotDrained))
		}
	}
	// Closing a Contained job ends what is still in it: a failure there may leave descendants
	// running, like a failed termination. A Detached job only leaks its handle, which is still
	// reported with whatever else went wrong.
	var relErr error
	if err := proc.Close(); err != nil {
		if mode == winsys.Contained {
			killErrs = append(killErrs, err)
		} else {
			relErr = fmt.Errorf("release the job of %s: %w", c.Argv[0], err)
		}
	}
	var kerr error
	if len(killErrs) > 0 {
		kerr = &GroupKillError{Err: errors.Join(killErrs...)}
	}

	res := CmdResult{
		Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(),
		StdoutDropped: stdout.dropped, StderrDropped: stderr.dropped,
	}
	if !killed {
		res.Ended = ended
	}
	if killed {
		res.ExitCode = -1
		// errors.Join keeps errors.Is(err, ctx.Err()) true and still reports a failed termination.
		return res, errors.Join(ctx.Err(), kerr, relErr)
	}
	if kerr != nil {
		return res, errors.Join(kerr, relErr)
	}
	var ee *exec.ExitError
	switch {
	case exitErr == nil:
	case errors.Is(exitErr, exec.ErrWaitDelay):
		// The command exited but a handle outside the job kept its output open.
		res.OutputIncomplete = true
	case errors.As(exitErr, &ee):
		res.ExitCode = ee.ExitCode()
		res.OutputIncomplete = stdout.cut || stderr.cut
	default:
		return res, errors.Join(fmt.Errorf("wait %s: %w", c.Argv[0], exitErr), relErr)
	}
	if werr != nil {
		return res, errors.Join(fmt.Errorf("wait for %s to exit: %w", c.Argv[0], werr), relErr)
	}
	return res, relErr
}

// leftovers names what still runs in a command's job after the command itself has exited and what
// is just finishing had a moment to. There is no polite end on Windows: a job can only be
// terminated, and a program without a window can't be asked by another console.
func leftovers(j *winsys.Job) []string {
	for end := time.Now().Add(proctree.Defaults.Settle); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if n, err := j.ActiveProcesses(); err != nil || n == 0 {
			return nil
		}
	}
	var procs []proctree.Proc
	for _, n := range j.Programs() {
		if !strings.EqualFold(n, "conhost.exe") { // the system's own, one per console
			procs = append(procs, proctree.Proc{Name: n})
		}
	}
	return proctree.Names(procs)
}

// terminateJob ends every process in the command's job. If that fails, the leader we hold is
// killed directly so a stuck command cannot outlast its deadline, and the failure is still
// reported: its descendants may be running.
func terminateJob(cmd *exec.Cmd, p *winsys.Process) error {
	err := p.Terminate()
	if err == nil {
		return nil
	}
	if kerr := cmd.Process.Kill(); kerr != nil && !errors.Is(kerr, os.ErrProcessDone) {
		return fmt.Errorf("terminate job of process %d: %w (and killing the process: %v)", p.Pid(), err, kerr)
	}
	return fmt.Errorf("terminate job of process %d: %w (the process itself was killed)", p.Pid(), err)
}

// resolveProgram returns the program to create, its argv and, for an approved shell line only,
// the raw command line cmd.exe gets. Everything else is resolved like an agent CLI: an absolute
// .exe, or a bare name looked up in the PATH of env (matched case-insensitively, never the
// current directory), where an npm .cmd shim becomes node.exe plus its script. A .cmd or .bat is
// never run, and no shell ever gets an argv it would parse as shell syntax.
func resolveProgram(argv, env []string) (path string, args []string, cmdLine string, err error) {
	if exe, line, ok := shellLine(argv); ok {
		// RunProcess callers get the same refusal run_command gives before approval.
		raw, err := shellCommandLine(exe, line)
		if err != nil {
			return "", nil, "", err
		}
		return exe, append([]string(nil), argv...), raw, nil
	}
	if exe, modules, err := trustedPowerShell(); err == nil && isPowerShellArgv(argv, exe, modules) {
		return exe, slices.Clone(argv), "", nil
	}
	ac, err := winsys.ResolveAgent(argv[0], env)
	if err != nil {
		return "", nil, "", err
	}
	switch strings.ToLower(filepath.Base(ac.Path)) {
	case "cmd.exe", "powershell.exe", "pwsh.exe":
		return "", nil, "", errShellProgram
	}
	return ac.Path, ac.Argv(argv[1:]...), "", nil
}
