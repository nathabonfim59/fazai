package autostart

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// System is the systemd user unit. It fails without a config folder or a path to this program.
func System() (Host, error) {
	conf, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("autostart: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("autostart: %w", err)
	}
	return &systemd{run: systemctl, dir: filepath.Join(conf, "systemd", "user"), exe: exe}, nil
}

func systemctl(ctx context.Context, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "systemctl", append([]string{"--user", "--no-pager", "--no-ask-password"}, args...)...)
	c.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0")
	c.WaitDelay = time.Second
	out, err := c.CombinedOutput()
	return string(out), err
}
