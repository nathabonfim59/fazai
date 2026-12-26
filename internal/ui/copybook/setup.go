package copybook

import "fmt"

// Setup page copy: check titles, the compositor and diagnostics notes, the summary line,
// the section with the compositor's bindings and the autostart hint. The health text itself arrives from the
// backend with its fix already written and is shown literally; only the page's own framing
// has keys here.
const (
	// SetupHeadline is the page's header.
	SetupHeadline Key = "Setup"

	// SetupIntro leads the page above the checks.
	SetupIntro Key = "What fazai needs to work"

	// SetupChecks heads the list of checks.
	SetupChecks Key = "Checks"

	// SetupOptional tags the checks fazai works without.
	SetupOptional Key = "Optional"
	// Accessible names of a check row's mark; the shape alone carries the state on screen.
	SetupMarkOK     Key = "Working"
	SetupMarkFailed Key = "Not working"
	// SetupMarkUnchecked names the agent check's mark after the saved agent changed:
	// the check hasn't run for it yet, so it is neither working nor failed.
	SetupMarkUnchecked Key = "Not checked yet"

	// Check row titles, the names `fazai doctor` prints. SetupCheckClaude doubles as the
	// agent's display name (see agent.go): the first row speaks for the saved agent.
	SetupCheckClaude   Key = "Claude Code"
	SetupCheckHex      Key = "Hex"
	SetupCheckTakeover Key = "Takeover detection"
	SetupCheckInput    Key = "Virtual input"
	SetupCheckCapture  Key = "Screen capture"
	SetupCheckA11y     Key = "Accessibility bus"
	SetupCheckBrowser  Key = "Browser extension"
	SetupCheckSpeech   Key = "Speaking aloud"

	// The browser row's install link, shown while the extension is disconnected.
	// SetupBrowserGuide is Part W's published guide, the link's target.
	SetupBrowserInstall Key = "Install the browser extension"
	SetupBrowserGuide   Key = "https://nathabonfim59.github.io/fazai/browser"

	// SetupChecking is the summary line while the agent check hasn't run for the new
	// agent: the page never claims health it doesn't know.
	SetupChecking Key = "Checking the new agent…"

	// SetupCompositorNote explains what virtual input and screen capture need.
	SetupCompositorNote Key = "Use niri, sway or Hyprland for virtual input and screen capture."
	// SetupDoctorNote points at the command-line check report while any check fails.
	SetupDoctorNote Key = "Run fazai doctor for diagnostics."

	// SetupHealthy is the summary line while no required check fails.
	SetupHealthy Key = "Everything fazai needs is working."

	// SetupRecheck labels the button that runs the checks again.
	SetupRecheck Key = "Check again"

	// The input group, offered under the checks on Linux while fazai can't watch the mouse and
	// keyboard and the user isn't in the group.
	SetupGroupTitle Key = "Let fazai see when you take over"
	SetupGroupWhat  Key = "fazai pauses when you touch the mouse or keyboard. For that, your user has to be in the input group."
	// SetupGroupMeans is the price of the group, which the user has to know before joining.
	SetupGroupMeans Key = "The group applies to every program you run, not only to fazai: each of them can then read all your keys, passwords included. fazai only looks for activity and never keeps what you type."
	SetupGroupRuns  Key = "The button runs this command as administrator, and your system asks for your password:"
	SetupGroupAdd   Key = "Add me to the input group"
	// SetupGroupAdding replaces the button's label while the system asks for the password.
	SetupGroupAdding Key = "Waiting for your password…"
	SetupGroupAfter  Key = "It counts from your next login."
	SetupGroupLogin  Key = "You are in the input group now. Log out and back in, so that fazai can use it. If that isn't enough, restart the computer."
	SetupGroupBusy   Key = "Available when fazai has finished what it is doing."
	// Why nothing changed.
	SetupGroupDeclined Key = "Nothing was changed: the password wasn't given."
	SetupGroupRefused  Key = "Nothing was changed: the password wasn't accepted, or your system couldn't ask for it because no polkit agent runs. You can also run the command from the check above in a terminal."
	SetupGroupFailed   Key = "That didn't work. Run the command from the check above in a terminal."

	// The key bindings section, in niri's words. SetupBindsTalk explains the toggle: press to start,
	// press again to send. SetupBindsType names the text shortcut.
	SetupBindsTitle    Key = "niri keyboard shortcuts"
	SetupBindsIntro    Key = "Paste inside the binds {} section of ~/.config/niri/config.kdl, then reload."
	SetupBindsTalk     Key = "Press Mod+Alt+Space to start listening. Press it again to send."
	SetupBindsType     Key = "Mod+Alt+Return opens the HUD to type a request."
	SetupBindsCopy     Key = "Copy bindings"
	SetupBindsCopied   Key = "Bindings copied"
	SetupA11yCopyBinds Key = "Copy niri keyboard shortcuts"

	// The same section on sway and Hyprland, which call the key Super and can bind a release.
	SetupSwayBindsTitle        Key = "sway keyboard shortcuts"
	SetupSwayBindsIntro        Key = "Add these to ~/.config/sway/config, then reload."
	SetupA11yCopySway          Key = "Copy sway keyboard shortcuts"
	SetupHyprlandBindsTitle    Key = "Hyprland keyboard shortcuts"
	SetupHyprlandBindsIntro    Key = "Add these to ~/.config/hypr/hyprland.lua. Hyprland reads it again when you save."
	SetupHyprlandOldBindsIntro Key = "Add these to ~/.config/hypr/hyprland.conf. Hyprland reads it again when you save."
	SetupA11yCopyHyprland      Key = "Copy Hyprland keyboard shortcuts"
	SetupSuperTalk             Key = "Press Super+Alt+Space to start listening. Press it again to send."
	SetupSuperType             Key = "Super+Alt+Return opens the HUD to type a request."
	SetupBindsHold             Key = "To hold the keys while you talk instead, bind fazai ctl talk start to the press and fazai ctl talk stop to the release."

	// Autostart section: how fazai launches with the session.
	SetupStartupTitle   Key = "Start at login"
	SetupStartupHint    Key = "Start fazai automatically when your Wayland session begins."
	SetupStartupCommand Key = "systemctl --user enable --now fazai"
)

const (
	setupProblemOne   = "%d problem to fix"
	setupProblemOther = "%d problems to fix"
)

// SetupProblems formats the failed-checks line like `fazai doctor` does: "1 problem to
// fix", "3 problems to fix".
func SetupProblems(n int) string {
	f := setupProblemOther
	if n == 1 {
		f = setupProblemOne
	}
	return fmt.Sprintf(f, n)
}
