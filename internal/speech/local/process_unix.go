//go:build !windows

package local

import (
	"os/exec"
	"syscall"
)

const helperName = "fazai-voice"

// keptEnv is what ALSA, PipeWire and PulseAudio use to find the user's sound server, and what
// macOS needs for its own.
var keptEnv = []string{
	"HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "TMPDIR",
	"PULSE_SERVER", "PULSE_COOKIE", "PULSE_RUNTIME_PATH", "PULSE_SINK",
	"PIPEWIRE_REMOTE", "PIPEWIRE_RUNTIME_DIR", "PIPEWIRE_ALSA",
	"ALSA_CONFIG_PATH", "ALSA_CONFIG_DIR", "ALSA_PLUGIN_DIR", "ALSA_CARD",
}

// startOwned starts the helper. It ends with fazai because its input then closes, however fazai
// ended. (Linux's parent-death signal isn't used: it follows the thread, not the program, and Go
// may end the thread that started the helper.)
func startOwned(cmd *exec.Cmd) (kill, release func(), err error) {
	// Its own group: Ctrl+C in a terminal is for fazai, which then stops the helper.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	// os.Process never signals a process it has already reaped.
	return func() { _ = cmd.Process.Kill() }, func() {}, nil
}
