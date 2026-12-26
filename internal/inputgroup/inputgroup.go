//go:build linux

// Package inputgroup adds the user to the input group, which lets fazai see that they touched the
// mouse or keyboard. It takes one fixed command, run as root by polkit's pkexec, which asks for
// the password in the desktop's own window. Nothing in the command comes from settings, from the
// environment or from the agent: the user is the one this process runs as.
package inputgroup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Name is the group that may read /dev/input.
const Name = "input"

// State is where the user stands with the group.
type State int

const (
	Unknown State = iota // it can't be read, or this system has no such group or user
	Outside              // not a member
	Waiting              // a member, but this session began before that: a new login is needed
	Inside               // this process has the group
)

// Why Add changed nothing.
var (
	ErrDeclined = errors.New("inputgroup: the password was not given")
	ErrRefused  = errors.New("inputgroup: polkit refused: a wrong password, or nothing could ask for it")
	ErrMissing  = errors.New("inputgroup: pkexec or usermod is not installed")
)

// addTimeout bounds the wait for the password.
const addTimeout = 5 * time.Minute

// Group is the system's input group. The zero value is not usable; see System.
type Group struct {
	pkexec  string
	usermod []string // the first that exists is run

	uid    func() int
	person func(uid string) (*user.User, error)
	group  func(name string) (*user.Group, error)
	joined func(*user.User) ([]string, error) // by the system's records
	has    func() ([]int, error)              // this process's
	run    func(ctx context.Context, argv []string) (code int, err error)
}

// System is the real one.
func System() *Group {
	return &Group{
		pkexec: "/usr/bin/pkexec", usermod: []string{"/usr/sbin/usermod", "/usr/bin/usermod"},
		uid: os.Getuid, person: user.LookupId, group: user.LookupGroup,
		joined: (*user.User).GroupIds, has: os.Getgroups, run: run,
	}
}

// State reads where the user stands now.
func (g *Group) State() State {
	in, err := g.group(Name)
	if err != nil {
		return Unknown
	}
	if ids, err := g.has(); err == nil && slices.ContainsFunc(ids, func(id int) bool { return strconv.Itoa(id) == in.Gid }) {
		return Inside
	}
	who, err := g.who()
	if err != nil {
		return Unknown
	}
	ids, err := g.joined(who)
	switch {
	case err != nil:
		return Unknown
	case slices.Contains(ids, in.Gid):
		return Waiting
	}
	return Outside
}

// plainName is a user name that is safe as an argument and reads as itself.
var plainName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

func (g *Group) who() (*user.User, error) {
	id := g.uid()
	if id == 0 {
		return nil, errors.New("inputgroup: root needs no group")
	}
	u, err := g.person(strconv.Itoa(id))
	if err != nil {
		return nil, fmt.Errorf("inputgroup: who runs fazai: %w", err)
	}
	if u.Uid != strconv.Itoa(id) || !plainName.MatchString(u.Username) {
		return nil, fmt.Errorf("inputgroup: the user name %q can't be used in a command", u.Username)
	}
	return u, nil
}

func (g *Group) argv() ([]string, error) {
	u, err := g.who()
	if err != nil {
		return nil, err
	}
	if !program(g.pkexec) {
		return nil, ErrMissing
	}
	for _, p := range g.usermod {
		if program(p) {
			// Without the internal agent pkexec never asks on a terminal nobody looks at.
			return []string{g.pkexec, "--disable-internal-agent", p, "-aG", Name, u.Username}, nil
		}
	}
	return nil, ErrMissing
}

func program(path string) bool {
	i, err := os.Stat(path)
	return err == nil && i.Mode().IsRegular() && i.Mode()&0o111 != 0
}

// Command is exactly what Add runs, to show before it does.
func (g *Group) Command() (string, error) {
	argv, err := g.argv()
	return strings.Join(argv, " "), err
}

// Add adds the user to the group. It blocks while the desktop asks for the password, so it must
// not run on a UI thread. Only the user's own press may call it.
func (g *Group) Add(ctx context.Context) error {
	argv, err := g.argv()
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, addTimeout)
	defer stop()
	code, err := g.run(ctx, argv)
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("inputgroup: wait for the password: %w", ctx.Err())
	case err != nil:
		return fmt.Errorf("inputgroup: %w", err)
	}
	// pkexec(1): 126 when the dialog was dismissed, 127 when it couldn't authorize; else usermod's.
	switch code {
	case 0:
	case 126:
		return ErrDeclined
	case 127:
		return ErrRefused
	default:
		return fmt.Errorf("inputgroup: usermod ended with code %d", code)
	}
	if s := g.State(); s != Waiting && s != Inside {
		return errors.New("inputgroup: usermod reported success, but the user is not in the group")
	}
	return nil
}

func run(ctx context.Context, argv []string) (int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		slog.Info("inputgroup: "+argv[0], "output", string(out[:min(len(out), 500)]))
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return exit.ExitCode(), nil
	}
	return 0, err
}
