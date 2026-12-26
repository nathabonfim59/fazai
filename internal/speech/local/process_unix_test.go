//go:build !windows

package local

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// alive also counts a zombie, which still answers the null signal.
func alive(pid string) bool {
	n, err := strconv.Atoi(pid)
	if err != nil || unix.Kill(n, 0) != nil {
		return false
	}
	// One that ended stays in the list until its parent asks, which not every container's first
	// process does. Only Linux has this file; the state follows the name.
	stat, _ := os.ReadFile("/proc/" + pid + "/stat")
	_, state, _ := bytes.Cut(stat, []byte(") "))
	return !bytes.HasPrefix(state, []byte("Z"))
}

// fakeFazai speaks until it is killed.
func fakeFazai(helper, dir string) {
	e := newEngine(helper, dir)
	e.model.files = tiny
	_ = e.Speak(context.Background(), line("long"))
}

// However fazai ends, the helper ends too.
func TestHelperEndsWithFazai(t *testing.T) {
	f := newFixture(t, "")
	voices := filepath.Dir(f.dir)
	fazai := exec.Command(linkSelf(t, t.TempDir(), "fake-fazai"), f.helper, voices)
	if err := fazai.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fazai.Process.Kill(); _ = fazai.Wait() }()
	f.note("request")
	pid := f.note("pid")
	if !alive(pid) {
		t.Fatal("the helper isn't running")
	}
	if err := fazai.Process.Signal(os.Kill); err != nil {
		t.Fatal(err)
	}
	_ = fazai.Wait()
	for end := time.Now().Add(5 * time.Second); alive(pid); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the helper outlives fazai")
		}
	}
}
