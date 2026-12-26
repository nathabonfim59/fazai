//go:build linux

package inputgroup

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// stand is a system with stand-ins for both programs; nothing here runs the real ones.
func stand(t *testing.T, script string) (g *Group, args string, members *[]string) {
	t.Helper()
	dir := t.TempDir()
	args = filepath.Join(dir, "args")
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	members = &[]string{"1000"}
	g = &Group{
		pkexec:  write("pkexec", `printf '%s\n' "$@" > '`+args+`'; env >> '`+args+`'; `+script),
		usermod: []string{filepath.Join(dir, "none"), write("usermod", "exit 99")},
		uid:     func() int { return 1000 },
		person:  func(id string) (*user.User, error) { return &user.User{Uid: id, Username: "ana"}, nil },
		group:   func(string) (*user.Group, error) { return &user.Group{Gid: "97", Name: Name}, nil },
		joined:  func(*user.User) ([]string, error) { return *members, nil },
		has:     func() ([]int, error) { return []int{1000}, nil },
		run:     run,
	}
	return g, args, members
}

func TestAddRunsOneFixedCommand(t *testing.T) {
	t.Setenv("USER", "root; reboot")
	t.Setenv("LOGNAME", "mallory")
	t.Setenv("FAZAI_SECRET", "x")
	g, args, members := stand(t, "exit 0")
	shown, err := g.Command()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(args); err == nil {
		t.Fatal("showing the command ran it")
	}
	*members = append(*members, "97")
	if err := g.Add(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	want := "--disable-internal-agent\n" + g.usermod[1] + "\n-aG\ninput\nana\n"
	if !strings.HasPrefix(string(got), want) {
		t.Errorf("ran with\n%s, want\n%s", got, want)
	}
	if shown != g.pkexec+" "+strings.ReplaceAll(strings.TrimSpace(want), "\n", " ") {
		t.Errorf("shown as %q", shown)
	}
	if strings.Contains(string(got), "mallory") || strings.Contains(string(got), "FAZAI_SECRET") {
		t.Error("fazai's environment went along")
	}
}

func TestSystemNamesTheRealPrograms(t *testing.T) {
	g := System()
	if g.pkexec != "/usr/bin/pkexec" || strings.Join(g.usermod, " ") != "/usr/sbin/usermod /usr/bin/usermod" {
		t.Errorf("runs %s and %s", g.pkexec, g.usermod)
	}
}

func TestAddSaysWhyNot(t *testing.T) {
	for script, want := range map[string]error{"exit 126": ErrDeclined, "exit 127": ErrRefused} {
		g, _, _ := stand(t, script)
		if err := g.Add(t.Context()); !errors.Is(err, want) {
			t.Errorf("%s: %v", script, err)
		}
	}
	g, _, _ := stand(t, "exit 6")
	if err := g.Add(t.Context()); err == nil || !strings.Contains(err.Error(), "code 6") {
		t.Errorf("a failed usermod: %v", err)
	}
	g, _, _ = stand(t, "exit 0")
	if err := g.Add(t.Context()); err == nil {
		t.Error("a success that changed nothing was believed")
	}
	g, _, _ = stand(t, "exit 0")
	g.pkexec += "-gone"
	if _, err := g.Command(); !errors.Is(err, ErrMissing) {
		t.Errorf("without pkexec: %v", err)
	}
	g, args, _ := stand(t, "exit 0")
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := g.Add(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := os.Stat(args); err == nil {
		t.Error("it ran after its cancel")
	}
}

func TestOnlyAPlainUserIsAdded(t *testing.T) {
	for _, name := range []string{"", "-R/tmp", "ana;id", "ana b", "ana\n", "../ana", "aña"} {
		g, args, _ := stand(t, "exit 0")
		g.person = func(id string) (*user.User, error) { return &user.User{Uid: id, Username: name}, nil }
		if err := g.Add(t.Context()); err == nil {
			t.Errorf("%q was taken", name)
		}
		if _, err := os.Stat(args); err == nil {
			t.Errorf("a command ran for %q", name)
		}
	}
	g, _, _ := stand(t, "exit 0")
	g.uid = func() int { return 0 }
	if _, err := g.Command(); err == nil {
		t.Error("offered to root")
	}
}

func TestState(t *testing.T) {
	g, _, members := stand(t, "")
	if s := g.State(); s != Outside {
		t.Errorf("outside is %d", s)
	}
	*members = append(*members, "97")
	if s := g.State(); s != Waiting {
		t.Errorf("before a new login is %d", s)
	}
	g.has = func() ([]int, error) { return []int{1000, 97}, nil }
	if s := g.State(); s != Inside {
		t.Errorf("inside is %d", s)
	}
	g.group = func(string) (*user.Group, error) { return nil, user.UnknownGroupError(Name) }
	if s := g.State(); s != Unknown {
		t.Errorf("no such group is %d", s)
	}
}
