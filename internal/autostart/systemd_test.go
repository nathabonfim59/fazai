package autostart

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSystemctl keeps what systemd would know of fazai.service. packaged is a unit outside the
// user's folder.
type fakeSystemctl struct {
	t        *testing.T
	dir      string
	packaged bool
	word     string // for is-enabled, over what follows from the rest
	on       bool
	loaded   bool // the unit in dir was read by a daemon-reload
	calls    []string
	fail     error
}

func (f *fakeSystemctl) run(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.fail != nil {
		return "Failed to connect to bus: No such file or directory\n", f.fail
	}
	there := f.packaged || f.loaded
	switch args[0] {
	case "daemon-reload":
		_, err := os.Stat(filepath.Join(f.dir, unitName))
		f.loaded = err == nil
		return "", nil
	case "is-enabled":
		switch {
		case f.word != "":
			return f.word + "\n", errors.New("exit status 1")
		case !there:
			return "not-found\n", errors.New("exit status 4")
		case f.on:
			return "enabled\n", nil
		}
		return "disabled\n", errors.New("exit status 1")
	case "enable", "disable":
		if !there {
			return "Unit fazai.service does not exist\n", errors.New("exit status 1")
		}
		f.on = args[0] == "enable"
		return "", nil
	}
	f.t.Errorf("systemctl %v", args)
	return "", nil
}

func newSystemd(t *testing.T) (*systemd, *fakeSystemctl) {
	dir := filepath.Join(t.TempDir(), "systemd", "user")
	f := &fakeSystemctl{t: t, dir: dir}
	return &systemd{run: f.run, dir: dir, exe: "/opt/a b/fazai"}, f
}

func want(t *testing.T, h Host, on bool, why Reason) State {
	t.Helper()
	st, err := h.State(t.Context())
	if err != nil || st.On != on || st.Reason != why {
		t.Errorf("state %+v, %v; want on %v, reason %d", st, err, on, why)
	}
	return st
}

func set(t *testing.T, h Host, on bool) {
	t.Helper()
	if err := h.Set(t.Context(), on); err != nil {
		t.Fatalf("set %v: %v", on, err)
	}
}

func TestSystemdPackagedUnit(t *testing.T) {
	s, f := newSystemd(t)
	f.packaged = true
	want(t, s, false, Plain)
	set(t, s, true)
	want(t, s, true, Plain)
	if _, err := os.Stat(s.file()); err == nil {
		t.Error("wrote a unit over the packaged one")
	}
	set(t, s, false)
	want(t, s, false, Plain)
	for _, c := range f.calls {
		if strings.Contains(c, "--now") || strings.HasPrefix(c, "start") || strings.HasPrefix(c, "stop") {
			t.Errorf("systemctl %s touches the running fazai", c)
		}
	}
}

func TestSystemdOwnUnit(t *testing.T) {
	s, _ := newSystemd(t)
	set(t, s, false) // nothing there
	set(t, s, true)
	want(t, s, true, Plain)
	b, err := os.ReadFile(s.file())
	if err != nil || !strings.Contains(string(b), `ExecStart="/opt/a b/fazai" daemon`) {
		t.Fatalf("unit %q, %v", b, err)
	}
	moved := &systemd{run: s.run, dir: s.dir, exe: "/new/fazai"}
	want(t, moved, true, OtherCopy)
	set(t, moved, true)
	want(t, moved, true, Plain)
	set(t, moved, false)
	want(t, moved, false, Plain)
	if left, _ := os.ReadDir(s.dir); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestSystemdKeepsTheUsersUnit(t *testing.T) {
	s, f := newSystemd(t)
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mine := "[Service]\nExecStart=/home/me/fazai daemon\n"
	if err := os.WriteFile(s.file(), []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(t.Context(), true); !errors.Is(err, ErrElsewhere) { // systemd hasn't read it yet
		t.Errorf("over an unread unit: %v", err)
	}
	f.loaded = true
	set(t, s, true)
	want(t, s, true, Plain)
	set(t, s, false)
	if b, err := os.ReadFile(s.file()); err != nil || string(b) != mine {
		t.Errorf("the user's unit is %q, %v", b, err)
	}
}

func TestSystemdWords(t *testing.T) {
	s, f := newSystemd(t)
	for word, why := range map[string]Reason{"masked": Unavailable, "static": Unavailable, "disabled": Plain,
		"Failed to get unit file state for fazai.service: No such file or directory": Plain} {
		f.word = word
		want(t, s, false, why)
	}
	f.fail = errors.New("exit status 1")
	if st, err := s.State(t.Context()); err == nil {
		t.Errorf("without a user bus: %+v", st)
	}
}

// Both units start fazai the same way.
func TestUnitIsThePackagedOne(t *testing.T) {
	b, err := os.ReadFile("../../packaging/fazai.service")
	if err != nil {
		t.Fatal(err)
	}
	lines := func(s string) (out []string) {
		for l := range strings.Lines(s) {
			if l = strings.TrimSpace(l); l != "" && l[0] != '#' {
				out = append(out, l)
			}
		}
		return out
	}
	got := strings.ReplaceAll(strings.Join(lines(unitText("/usr/bin/fazai")), "\n"), `"/usr/bin/fazai"`, "/usr/bin/fazai")
	if packaged := strings.Join(lines(string(b)), "\n"); got != packaged {
		t.Errorf("fazai's unit:\n%s\n\nthe packaged one:\n%s", got, packaged)
	}
	if got := unitQuote(`/a "b"/50%$x\`); got != `"/a \"b\"/50%%$$x\\"` {
		t.Errorf("quoted %s", got)
	}
}
