package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nathabonfim59/fazai/internal/ownproc"
	"github.com/nathabonfim59/fazai/internal/proctree"
)

// keeperSlack is how much longer than its own limits a keeper may take before it counts as stuck.
const keeperSlack = 3 * time.Second

var errKeeperGone = errors.New("the process that watches over it ended too early")

// self is this very binary, also after an update replaced its file.
const self = "/proc/self/exe"

// keepers are the programs to use as a keeper, the best first: the small one beside fazai's or
// where the package puts it, and fazai's own, which is always there but loads GTK. PATH isn't
// searched.
var keepers = sync.OnceValue(func() []string {
	exe, err := os.Executable()
	if err != nil {
		return []string{self}
	}
	return keepersFor(exe)
})

func keepersFor(exe string) []string {
	dir := filepath.Dir(exe)
	for _, p := range []string{filepath.Join(dir, proctree.KeeperName), filepath.Join(dir, "..", "lib", "fazai", proctree.KeeperName)} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
			return []string{p, self}
		}
	}
	return []string{self}
}

// runAll runs c under a keeper (see proctree.KeeperName), which ends everything the command
// started before it reports.
func runAll(ctx context.Context, c Cmd, path string) (CmdResult, error) {
	return runKept(ctx, c, path, keepers())
}

func runKept(ctx context.Context, c Cmd, path string, keepers []string) (res CmdResult, err error) {
	for _, k := range keepers {
		var unfit bool
		if res, unfit, err = runUnder(ctx, c, path, k); !unfit {
			break
		}
	}
	return res, err
}

// runUnder is runKept with one keeper. unfit means that this keeper could not do it and started
// nothing.
func runUnder(ctx context.Context, c Cmd, path, keeper string) (_ CmdResult, unfit bool, _ error) {
	fail := func(unfit bool, err error) (CmdResult, bool, error) {
		return CmdResult{}, unfit, fmt.Errorf("start %s: %w", c.Argv[0], err)
	}
	controlR, control, err := os.Pipe()
	if err != nil {
		return fail(false, err)
	}
	defer control.Close()
	defer controlR.Close()
	report, reportW, err := os.Pipe()
	if err != nil {
		return fail(false, err)
	}
	defer report.Close()
	defer reportW.Close()

	cmd := exec.Command(keeper)
	cmd.Args = append([]string{proctree.KeeperName, proctree.Protocol, path}, c.Argv...)
	cmd.Dir = c.Dir
	own := ownproc.From(ctx)
	cmd.Env = append([]string{}, own.Env(c.Env)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = drainDelay
	cmd.ExtraFiles = []*os.File{controlR, reportW} // proctree.ControlFD, ReportFD
	stdout, stderr := limitBuffer{max: c.MaxOutput}, limitBuffer{max: c.MaxOutput}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if len(c.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	if err := cmd.Start(); err != nil {
		return fail(true, err)
	}
	controlR.Close()
	reportW.Close()
	own.Started(cmd.Process.Pid, nil) // the keeper: the parents of everything the command starts lead to it
	_, _ = control.Write([]byte{1})   // a keeper that is gone already shows below

	said := make(chan *proctree.Report, 1)
	go func() {
		r := new(proctree.Report)
		if json.NewDecoder(report).Decode(r) != nil {
			r = nil
		}
		said <- r
	}()
	var r *proctree.Report
	select {
	case r = <-said:
	case <-ctx.Done():
		control.Close() // stops the command
		select {
		case r = <-said:
		case <-time.After(proctree.Defaults.Total() + keeperSlack):
		}
	}
	if r == nil {
		// Its death takes the command along (Pdeathsig), but what that started may still run.
		_ = cmd.Process.Kill()
	}
	own.Exited()
	waitErr := cmd.Wait()

	res := CmdResult{
		Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(),
		StdoutDropped: stdout.dropped, StderrDropped: stderr.dropped,
		OutputIncomplete: errors.Is(waitErr, exec.ErrWaitDelay) || stdout.cut || stderr.cut,
	}
	switch {
	case r == nil:
		res.ExitCode = -1
		return res, false, errors.Join(ctx.Err(), &GroupKillError{Err: errKeeperGone})
	case r.Refused:
		return fail(true, errors.New("the keeper is of another version"))
	case r.Errno != 0:
		return fail(false, &os.PathError{Op: "fork/exec", Path: path, Err: syscall.Errno(r.Errno)})
	}
	res.ExitCode, res.Ended = r.Exit, r.Ended
	var kerr error
	switch {
	case len(r.Left) > 0:
		kerr = &GroupKillError{Err: fmt.Errorf("still running: %s (%s)", strings.Join(r.Left, ", "), r.Err)}
	case r.Err != "":
		kerr = &GroupKillError{Err: errors.New(r.Err)}
	}
	if r.Stopped {
		if ctx.Err() == nil {
			return res, false, errors.Join(errors.New("the command was stopped from outside fazai"), kerr)
		}
		return res, false, errors.Join(ctx.Err(), kerr)
	}
	return res, false, kerr
}
