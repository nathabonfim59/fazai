package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/nathabonfim59/fazai/internal/proctree"
)

// keeperSlack is how much longer than its own limits a keeper may take before it counts as stuck.
const keeperSlack = 3 * time.Second

var errKeeperGone = errors.New("the process that watches over it ended too early")

// runAll runs c under a keeper (see proctree.KeeperName), which ends everything the command
// started before it reports.
func runAll(ctx context.Context, c Cmd, path string) (CmdResult, error) {
	fail := func(err error) (CmdResult, error) {
		return CmdResult{}, fmt.Errorf("start %s: %w", c.Argv[0], err)
	}
	controlR, control, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	defer control.Close()
	defer controlR.Close()
	report, reportW, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	defer report.Close()
	defer reportW.Close()

	// This very binary, also after an update replaced its file.
	cmd := exec.Command("/proc/self/exe")
	cmd.Args = append([]string{proctree.KeeperName, path}, c.Argv...)
	cmd.Dir = c.Dir
	cmd.Env = append([]string{}, c.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = drainDelay
	cmd.ExtraFiles = []*os.File{controlR, reportW} // proctree.ControlFD, ReportFD
	stdout, stderr := limitBuffer{max: c.MaxOutput}, limitBuffer{max: c.MaxOutput}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if len(c.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	controlR.Close()
	reportW.Close()
	_, _ = control.Write([]byte{1}) // a keeper that is gone already shows below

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
	waitErr := cmd.Wait()

	res := CmdResult{
		Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(),
		StdoutDropped: stdout.dropped, StderrDropped: stderr.dropped,
		OutputIncomplete: errors.Is(waitErr, exec.ErrWaitDelay) || stdout.cut || stderr.cut,
	}
	switch {
	case r == nil:
		res.ExitCode = -1
		return res, errors.Join(ctx.Err(), &GroupKillError{Err: errKeeperGone})
	case r.Errno != 0:
		return fail(&os.PathError{Op: "fork/exec", Path: path, Err: syscall.Errno(r.Errno)})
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
			return res, errors.Join(errors.New("the command was stopped from outside fazai"), kerr)
		}
		return res, errors.Join(ctx.Err(), kerr)
	}
	return res, kerr
}
