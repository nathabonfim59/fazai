//go:build windows

package agent

// platformDesktop names the desktop fazai drives, in the system prompt's first sentence.
const platformDesktop = "Windows desktop"

// a11yGapHint tells the model which apps expose no accessibility elements. UI Automation covers
// Win32, WPF, UWP and Chromium without flags; games and canvas- or custom-drawn windows are the gap.
const a11yGapHint = "The elements come from UI Automation. Some apps expose few or no elements (games, canvas-drawn and some custom-drawn windows); use screenshots and pointer tools there."

// runCommandShellHint follows "run_command executes exactly the command string you give it." It
// names the shells the tools layer really uses (internal/tools shellFor: the system cmd.exe with
// /d /s /c, one line only, or Windows PowerShell) so the model does not mix up their syntax.
const runCommandShellHint = " On Windows it runs as a single line through cmd.exe /d /s /c, so write cmd.exe syntax, not POSIX shell syntax. For PowerShell, set shell to \"powershell\" and give only the script, which may have several lines; never start powershell or pwsh from cmd.exe."

// keysHint has nothing to add: press_keys names the keys as this keyboard does.
const keysHint = ""
