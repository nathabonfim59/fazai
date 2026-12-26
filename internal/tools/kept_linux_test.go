package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/ownproc"
	"github.com/nathabonfim59/fazai/internal/proctree"
)

// Real processes, under the rules of command_exec_test.go.

// stayer writes a script that records itself in <name>.pid, then stays for ten seconds.
func stayer(t *testing.T, dir, name, body string) (script, pidFile string) {
	t.Helper()
	script, pidFile = filepath.Join(dir, name), filepath.Join(dir, name+".pid")
	text := "#!/bin/sh\necho \"$$ $(sed 's/.*) //' /proc/$$/stat | cut -d' ' -f20)\" > " + pidFile + ".tmp\nmv " + pidFile + ".tmp " + pidFile + "\n" + body + "\n"
	if err := os.WriteFile(script, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	trackProc(t, pidFile)
	return script, pidFile
}

const waitFor = `until [ -e "$0" ]; do sleep 0.02; done; `

// all is a ReapAll shell line that first waits for pidFile to exist, once start ran.
func all(dir, start, pidFile, rest string) Cmd {
	c := realCmd(dir, "/bin/sh", "-c", start+"\n"+waitFor+rest, pidFile)
	c.Lifetime = ReapAll
	return c
}

func TestReapAllEndsWhatLeftTheGroup(t *testing.T) {
	for name, start := range map[string]string{
		"background":  "$S &",
		"setsid":      "setsid $S &",
		"nohup":       "nohup $S >/dev/null 2>&1 &",
		"double fork": "(setsid sh -c '$S & exit' &)",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, pidFile := stayer(t, dir, "stay", "exec sleep 10")
			res, err := execRunner{}.Run(boundedCtx(t), all(dir, strings.ReplaceAll(start, "$S", s), pidFile, "echo out; exit 3"))
			if err != nil {
				t.Fatal(err)
			}
			// It has the script's name until it becomes sleep, just after its pid file is there.
			if res.ExitCode != 3 || string(res.Stdout) != "out\n" || res.OutputIncomplete || !slices.Contains([]string{"sleep", "stay"}, strings.Join(res.Ended, " ")) {
				t.Errorf("result %+v", res)
			}
			if id := waitProc(t, pidFile); id.alive() {
				t.Error("it outlived the command")
			}
		})
	}
}

func TestReapAllIsPoliteAndBounded(t *testing.T) {
	dir := t.TempDir()
	saver, savePid := stayer(t, dir, "saver", `trap 'sleep 0.3; echo saved > saved; exit' TERM; while :; do sleep 0.05; done`)
	deaf, deafPid := stayer(t, dir, "deaf", `trap '' TERM; while :; do sleep 0.05; done`)
	start := time.Now()
	res, err := execRunner{}.Run(boundedCtx(t), all(dir, "setsid "+saver+" & setsid "+deaf+" &", deafPid, "until [ -e "+savePid+" ]; do sleep 0.02; done"))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "saved")); string(b) != "saved\n" {
		t.Error("a program that was writing was cut off")
	}
	for _, f := range []string{savePid, deafPid} {
		if waitProc(t, f).alive() {
			t.Errorf("%s still runs", f)
		}
	}
	if d := time.Since(start); d < proctree.Defaults.Grace || d > proctree.Defaults.Total()+time.Second {
		t.Errorf("took %s", d)
	}
	if len(res.Ended) == 0 {
		t.Error("nothing was named")
	}
}

func TestReapAllStopEndsWhatLeftTheGroup(t *testing.T) {
	for _, timeout := range []bool{true, false} {
		dir := t.TempDir()
		s, pidFile := stayer(t, dir, "stay", "exec sleep 10")
		ctx, cancel := context.WithCancel(boundedCtx(t))
		want := context.Canceled
		if timeout {
			ctx, cancel = context.WithTimeout(boundedCtx(t), time.Second)
			want = context.DeadlineExceeded
		}
		type out struct {
			res CmdResult
			err error
		}
		done := make(chan out, 1)
		go func() {
			res, err := execRunner{}.Run(ctx, all(dir, "setsid "+s+" &", pidFile, "echo partial; sleep 10"))
			done <- out{res, err}
		}()
		id := waitProc(t, pidFile)
		if !timeout {
			time.Sleep(200 * time.Millisecond)
			cancel()
		}
		o := <-done
		cancel()
		if !errors.Is(o.err, want) || o.res.ExitCode != -1 || string(o.res.Stdout) != "partial\n" {
			t.Errorf("timeout %t: %+v, %v", timeout, o.res, o.err)
		}
		var ke *GroupKillError
		if errors.As(o.err, &ke) || id.alive() {
			t.Errorf("timeout %t: still running: %v", timeout, o.err)
		}
	}
}

func TestReapAllRunsTheCommandAsItIs(t *testing.T) {
	t.Setenv("FAZAI_TEST_SECRET", "leak")
	run := func(c Cmd) (CmdResult, error) {
		c.Lifetime = ReapAll
		return execRunner{}.Run(boundedCtx(t), c)
	}
	dir := t.TempDir()
	c := sh(dir, `cat; env; pwd; echo err >&2; ls /proc/self/fd | wc -l; echo "$0"`)
	c.Stdin, c.Env = []byte("in\n"), []string{"PATH=" + testPath, "A=1"}
	res, err := run(c)
	if err != nil || len(res.Ended) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	got := string(res.Stdout)
	for _, line := range []string{"in", "A=1", dir, "4", "/bin/sh"} { // ls has its own fourth
		if !strings.Contains("\n"+got, "\n"+line+"\n") {
			t.Errorf("no line %q in\n%s", line, got)
		}
	}
	if strings.Contains(got, "leak") || string(res.Stderr) != "err\n" {
		t.Errorf("stdout\n%s\nstderr %q", got, res.Stderr)
	}
	// "kill 0" is common in scripts: it ends the script's group, not the keeper.
	if res, err := run(sh(dir, "trap '' TERM; kill 0; exit 7")); err != nil || res.ExitCode != 7 {
		t.Errorf("kill 0: %+v, %v", res, err)
	}
	if res, err := run(sh(dir, "kill -9 $$")); err != nil || res.ExitCode != -1 {
		t.Errorf("killed by a signal: %+v, %v", res, err)
	}
	big := sh(dir, "exit 0") // reads nothing of its stdin
	big.Stdin = make([]byte, 1<<20)
	if res, err := run(big); err != nil || res.ExitCode != 0 {
		t.Errorf("unread stdin: %+v, %v", res, err)
	}
	if _, err := run(realCmd(dir, "fazai-no-such-binary")); err == nil || !strings.Contains(err.Error(), "start fazai-no-such-binary") {
		t.Errorf("a missing program: %v", err)
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(realCmd(dir, plain)); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "start "+plain) {
		t.Errorf("a file that can't run: %v", err)
	}
}

// Without its keeper the command itself goes too, and the result doesn't claim that all is gone.
func TestReapAllWithoutItsKeeper(t *testing.T) {
	dir := t.TempDir()
	s, pidFile := stayer(t, dir, "stay", "exec sleep 10")
	c := realCmd(dir, s)
	c.Lifetime = ReapAll
	done := make(chan error, 1)
	go func() { _, err := execRunner{}.Run(boundedCtx(t), c); done <- err }()
	id := waitProc(t, pidFile)
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(id.pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(stat)[strings.LastIndex(string(stat), ")")+1:])
	keeper, _ := strconv.Atoi(f[1])
	if keeper <= 1 || keeper == os.Getpid() {
		t.Fatalf("the parent is %d, no keeper", keeper)
	}
	if err := syscall.Kill(keeper, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	var ke *GroupKillError
	if err := <-done; !errors.As(err, &ke) {
		t.Errorf("err %v", err)
	}
	waitGone(t, id)
}

// What launch_app, open_url and open_file open stays, also beside and after a command.
func TestOpenedAppsOutliveCommands(t *testing.T) {
	for tool, args := range map[string]string{
		"launch_app": `{"app":"browser"}`, "open_url": `{"url":"https://example.com"}`, "open_file": `{"path":"$DIR/a.txt"}`,
	} {
		t.Run(tool, func(t *testing.T) {
			dir := realTemp(t)
			put(t, filepath.Join(dir, "a.txt"), "x", 0o644)
			app, appPid := stayer(t, dir, "app", "exec sleep 10")
			for _, opener := range []string{"gtk-launch", "xdg-open"} {
				put(t, filepath.Join(dir, opener), "#!/bin/sh\n"+app+" >/dev/null 2>&1 &\n", 0o755)
			}
			left, leftPid := stayer(t, dir, "left", "exec sleep 10")
			r, err := New(Dependencies{Exec: Exec{Dir: dir, Environ: func() []string { return []string{"PATH=" + dir + ":" + testPath} }}})
			if err != nil {
				t.Fatal(err)
			}
			call := func(tool, args string) string {
				t.Helper()
				p, err := r.Prepare(boundedCtx(t), tool, json.RawMessage(args))
				if err != nil {
					t.Fatal(err)
				}
				res, err := p.Run(boundedCtx(t))
				if err != nil {
					t.Fatal(err)
				}
				return resText(t, res)
			}
			command := jsonArgs(t, map[string]any{"command": "setsid " + left + " secret-argument &\nuntil [ -e " + leftPid + " ]; do sleep 0.02; done"})
			said := call("run_command", command)
			if !strings.Contains(said, "ended with it: sleep.") || !strings.Contains(said, "launch_app, open_url or open_file") || strings.Contains(said, "secret-argument") {
				t.Errorf("the command says %q", said)
			}
			call(tool, strings.ReplaceAll(args, "$DIR", dir)) // right after a command
			id := waitProc(t, appPid)
			call("run_command", `{"command":"true"}`) // and through the end of another
			if !id.alive() {
				t.Errorf("%s: what it opened was ended", tool)
			}
			if waitProc(t, leftPid).alive() {
				t.Error("what the command left still runs")
			}
		})
	}
}

// A stop returns at once under EndBehind and its outcome follows; a time limit still waits.
func TestEndBehind(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		dir := t.TempDir()
		deaf, pidFile := stayer(t, dir, "deaf", `trap '' TERM; while :; do sleep 0.05; done`)
		ctx, cancel := context.WithCancel(boundedCtx(t))
		defer cancel()
		taken := make(chan (<-chan error), 1)
		ctx = EndBehind(ctx, func(over <-chan error) { taken <- over })
		if timeout {
			var done context.CancelFunc
			ctx, done = context.WithTimeout(ctx, time.Second)
			defer done()
		}
		var stopped time.Time
		var id procID
		seen := make(chan struct{})
		go func() {
			defer close(seen)
			for ok := false; !ok; time.Sleep(5 * time.Millisecond) {
				id, ok = readProcFile(pidFile)
			}
			if stopped = time.Now(); !timeout {
				cancel()
			}
		}()
		_, err := execRunner{}.Run(ctx, all(dir, "setsid "+deaf+" &", pidFile, "sleep 10"))
		<-seen
		took := time.Since(stopped)
		if timeout {
			if !errors.Is(err, context.DeadlineExceeded) || id.alive() || len(taken) != 0 {
				t.Errorf("a time limit: %v, still there %t", err, id.alive())
			}
			continue
		}
		if !errors.Is(err, context.Canceled) || took > 500*time.Millisecond || !id.alive() {
			t.Fatalf("a stop: %v after %s", err, took)
		}
		var ke *GroupKillError
		if err := <-<-taken; errors.As(err, &ke) || id.alive() {
			t.Errorf("behind it: %v, still there %t", err, id.alive())
		}
	}
}

// The small keeper is preferred where it is installed, and fazai itself does it when that is
// missing, broken or of another version; the command still runs once only.
func TestWhichKeeper(t *testing.T) {
	root := t.TempDir()
	bin, lib := filepath.Join(root, "bin"), filepath.Join(root, "lib", "fazai")
	for _, d := range []string{bin, lib} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put := func(dir, body string, mode os.FileMode) string {
		p := filepath.Join(dir, proctree.KeeperName)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exe := filepath.Join(bin, "fazai")
	if got := keepersFor(exe); len(got) != 1 || got[0] != self {
		t.Errorf("none installed: %q", got)
	}
	packaged := put(lib, "not a program", 0o755)
	if got := keepersFor(exe); len(got) != 2 || got[0] != packaged || got[1] != self {
		t.Errorf("packaged: %q", got)
	}
	beside := put(bin, "#!/bin/sh\necho '{\"Refused\":true}' >&4\n", 0o644)
	if got := keepersFor(exe); got[0] != packaged {
		t.Errorf("one that can't run was taken: %q", got)
	}
	if err := os.Chmod(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := keepersFor(exe); got[0] != beside {
		t.Errorf("beside: %q", got)
	}
	for _, k := range []string{packaged, beside, filepath.Join(root, "missing")} {
		c := sh(root, "echo ran >> count; cat")
		c.Lifetime, c.Stdin = ReapAll, []byte("in")
		res, err := runKept(boundedCtx(t), c, "/bin/sh", []string{k, self})
		if err != nil || string(res.Stdout) != "in" {
			t.Errorf("%s: %+v, %v", k, res, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "count")); string(b) != "ran\nran\nran\n" {
		t.Errorf("the commands ran: %q", b)
	}
}

// An orphan in its own session that dropped the mark is still told, by the keeper alone.
func TestOrphanWithoutTheMarkIsTraced(t *testing.T) {
	dir := t.TempDir()
	s, pidFile := stayer(t, dir, "stay", "exec sleep 10")
	ctx, own := ownproc.Begin(boundedCtx(t), "A command", "")
	defer own.End()
	done := make(chan CmdResult, 1)
	go func() {
		r, _ := execRunner{}.Run(ctx, all(dir, "(env -u FAZAI_COMMAND setsid "+s+" &)", pidFile, "sleep 1"))
		done <- r
	}()
	id := waitProc(t, pidFile)
	if o := ownproc.Trace(ownproc.Caller{PID: id.pid, Accepted: ownproc.Now()}); !o.Ours || o.Command != own {
		t.Errorf("%+v", o)
	}
	if o := ownproc.Trace(ownproc.Caller{PID: os.Getpid(), Accepted: ownproc.Now()}); o.Ours {
		t.Errorf("fazai itself: %+v", o)
	}
	if r := <-done; len(r.Ended) != 1 || id.alive() {
		t.Errorf("%+v", r)
	}
}

// The mark is there once, or ownproc and what ends the leftovers could each go by another one.
func TestCommandHasOneMark(t *testing.T) {
	ctx, own := ownproc.Begin(boundedCtx(t), "A command", "")
	defer own.End()
	r, err := execRunner{}.Run(ctx, all(t.TempDir(), "env | grep -c ^FAZAI_COMMAND=", "/dev/null", ""))
	if err != nil || string(r.Stdout) != "1\n" {
		t.Errorf("%q, %v", r.Stdout, err)
	}
}

// A stop returns at once; until its programs are gone they still count as the command's.
func TestStoppedCommandStaysKnown(t *testing.T) {
	ctx, own := ownproc.Begin(boundedCtx(t), "A command", "")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	over := make(chan (<-chan error), 1)
	ctx = EndBehind(ctx, func(o <-chan error) { over <- o })
	dir := t.TempDir()
	s, pidFile := stayer(t, dir, "deaf", "trap '' TERM; while :; do sleep 0.1; done")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = execRunner{}.Run(ctx, all(dir, s, pidFile, "sleep 10"))
		own.End() // as run_command does
	}()
	id := waitProc(t, pidFile)
	cancel()
	<-done
	who := ownproc.Caller{PID: id.pid, Accepted: ownproc.Now()}
	if o := ownproc.Trace(who); !o.Ours || o.Command != own {
		t.Errorf("while it is being stopped: %+v", o)
	}
	<-<-over
	if id.alive() {
		t.Error("it still runs")
	}
	if o := ownproc.Trace(ownproc.Caller{PID: os.Getpid(), Accepted: ownproc.Now()}); o.Ours {
		t.Errorf("fazai itself: %+v", o)
	}
}
