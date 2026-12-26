package local

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

const helperName = "fazai-voice.exe"

// keptEnv is what Windows' own libraries expect to find.
var keptEnv = []string{"SystemRoot", "SystemDrive", "windir", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "APPDATA"}

// startOwned starts the helper in a job that ends with fazai, whichever way fazai ends.
func startOwned(cmd *exec.Cmd) (kill, release func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	p, err := winsys.Start(cmd, winsys.Contained)
	if err != nil {
		return nil, nil, err
	}
	kill = func() {
		// The job is closed once the helper was reaped; then there is nothing to end.
		if p.Terminate() != nil {
			_ = cmd.Process.Kill()
		}
	}
	return kill, func() { _ = p.Close() }, nil
}
