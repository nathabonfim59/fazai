package autostart

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The systemd user unit. The package installs one; without it, as in a build from source, fazai
// writes one of its own and takes it away again.

const (
	unitName = "fazai.service"
	// unitMark is the first line of a unit fazai wrote. It never touches one without it.
	unitMark = "# Written by fazai when you turned on Start at login. Turning it off deletes this file."
)

// systemd is the Host of Linux.
type systemd struct {
	// run runs systemctl --user with args and gives what it printed, also with an error.
	run func(ctx context.Context, args ...string) (string, error)
	dir string // the user's own units
	exe string // this program
}

// unitText is fazai's own unit, but for its path and the mark the packaged one.
func unitText(exe string) string {
	return unitMark + `
[Unit]
Description=fazai voice computer-use assistant (daemon)
Documentation=https://github.com/nathabonfim59/fazai
PartOf=graphical-session.target
After=niri.service
StartLimitIntervalSec=0

[Service]
ExecStart=` + unitQuote(exe) + ` daemon
Restart=on-failure
RestartSec=2

[Install]
WantedBy=graphical-session.target
`
}

// unitQuote is a path as ExecStart= takes it: quoted, with systemd's own expansions off.
func unitQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`, "\n", `\n`).Replace(s) + `"`
}

func (s *systemd) file() string { return filepath.Join(s.dir, unitName) }

// own is the unit fazai wrote, "" when there is none.
func (s *systemd) own() (string, error) {
	info, err := os.Lstat(s.file())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("autostart: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", nil // the user's link
	}
	b, err := os.ReadFile(s.file())
	if err != nil {
		return "", fmt.Errorf("autostart: %w", err)
	}
	if text := string(b); strings.HasPrefix(text, unitMark+"\n") {
		return text, nil
	}
	return "", nil
}

func (s *systemd) State(ctx context.Context) (State, error) {
	word, err := s.enabled(ctx)
	if err != nil {
		return State{}, err
	}
	switch word {
	case "enabled", "enabled-runtime":
		own, err := s.own()
		if err != nil {
			return State{}, err
		}
		if own != "" && own != unitText(s.exe) {
			return State{On: true, Reason: OtherCopy, Detail: s.file()}, nil
		}
		return State{On: true}, nil
	case "disabled", "not-found":
		return State{}, nil
	case "masked", "masked-runtime", "static", "indirect", "generated", "transient", "bad":
		return State{Reason: Unavailable, Detail: "systemctl --user: fazai is " + word}, nil
	}
	return State{Reason: Unavailable, Detail: "systemctl --user: " + word}, nil
}

// enabled is systemctl's word for the unit.
func (s *systemd) enabled(ctx context.Context) (string, error) {
	out, err := s.run(ctx, "is-enabled", unitName)
	word := strings.TrimSpace(out)
	switch {
	case word != "" && !strings.Contains(word, " ") && !strings.Contains(word, "\n"):
		return word, nil // it exits with an error for everything but enabled
	case strings.Contains(word, "No such file or directory") || strings.Contains(word, "does not exist"):
		if strings.Contains(word, unitName) { // an older systemctl; anything else is the bus missing
			return "not-found", nil
		}
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("autostart: systemctl: %w", ctx.Err())
	}
	if err == nil {
		err = errors.New("no answer")
	}
	return "", fmt.Errorf("autostart: systemctl: %w: %s", err, word)
}

// Set enables or disables the unit for the next login. It neither starts nor stops fazai now.
func (s *systemd) Set(ctx context.Context, on bool) error {
	if on {
		return s.turnOn(ctx)
	}
	own, err := s.own()
	if err != nil {
		return err
	}
	if word, err := s.enabled(ctx); err != nil || word == "not-found" && own == "" {
		return err
	}
	if out, err := s.run(ctx, "disable", unitName); err != nil {
		return fmt.Errorf("autostart: systemctl disable: %w: %s", err, strings.TrimSpace(out))
	}
	if own != "" {
		if err := os.Remove(s.file()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("autostart: %w", err)
		}
		if out, err := s.run(ctx, "daemon-reload"); err != nil {
			return fmt.Errorf("autostart: systemctl daemon-reload: %w: %s", err, strings.TrimSpace(out))
		}
	}
	return nil
}

func (s *systemd) turnOn(ctx context.Context) (err error) {
	word, err := s.enabled(ctx)
	if err != nil {
		return err
	}
	own, err := s.own()
	if err != nil {
		return err
	}
	if word == "not-found" || own != "" && own != unitText(s.exe) {
		if err := s.write(own != ""); err != nil {
			return err
		}
		if out, err := s.run(ctx, "daemon-reload"); err != nil {
			return fmt.Errorf("autostart: systemctl daemon-reload: %w: %s", err, strings.TrimSpace(out))
		}
	}
	if out, err := s.run(ctx, "enable", unitName); err != nil {
		return fmt.Errorf("autostart: systemctl enable: %w: %s", err, strings.TrimSpace(out))
	}
	return nil
}

// write puts fazai's unit in place, over an older one of its own only.
func (s *systemd) write(over bool) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("autostart: %w", err)
	}
	if !over {
		if _, err := os.Lstat(s.file()); err == nil {
			return fmt.Errorf("%w: %s", ErrElsewhere, s.file())
		}
	}
	tmp, err := os.CreateTemp(s.dir, ".fazai-*")
	if err != nil {
		return fmt.Errorf("autostart: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already when all went well
	_, err = tmp.WriteString(unitText(s.exe))
	err = errors.Join(err, tmp.Chmod(0o644), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), s.file())
	}
	if err != nil {
		return fmt.Errorf("autostart: write %s: %w", s.file(), err)
	}
	return nil
}
