package proctree

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestParseStat(t *testing.T) {
	const tail = " 0 0 0 0 0 0 0 0 0 20 0 1 0 4242 0 0"
	p, ok := parseStat(7, "7 (a) R (b)) S 3 5 5 0 -1"+tail)
	if !ok || p.ID != (ID{7, 4242}) || p.Parent != 3 || p.Group != 5 || p.Name != "a) R (b)" || p.Exiting {
		t.Errorf("%+v, %t", p, ok)
	}
	if p, _ := parseStat(7, "7 (x) Z 3 5 5 0 -1"+tail); !p.Exiting {
		t.Error("a zombie runs")
	}
	if p, _ := parseStat(7, "7 (x) Z 3 5 5 0 -1 0 0 0 0 0 0 0 0 0 20 0 2 0 4242 0 0"); p.Exiting {
		t.Error("a zombie with a running thread doesn't run")
	}
	if _, ok := parseStat(7, "7 (x"); ok {
		t.Error("a cut line was taken")
	}
	me, ok := read(os.Getpid())
	if !ok || me.Parent != os.Getppid() || me.Start == 0 {
		t.Errorf("this process reads as %+v", me)
	}
}

func TestSendSparesAReusedPid(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() { _ = cmd.Process.Kill(); <-done }()
	p, ok := read(cmd.Process.Pid)
	if !ok {
		t.Fatal("the process can't be read")
	}
	before := p
	before.Start-- // who had the pid earlier
	if err := send(before, unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("a stranger with a reused pid was killed")
	case <-time.After(200 * time.Millisecond):
	}
	if err := send(p, unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the process itself was not killed")
	}
}
