package copybook

import "github.com/nathabonfim59/fazai/internal/autostart"

// Starting at login. The switch acts at once and isn't part of what Save writes: the system keeps it.
const (
	StartupSwitch      Key = "Start fazai when I log in"
	StartupSwitchHint  Key = "This changes at once, without Save."
	startupUnavailable     = "fazai can't change this here."
	startupNoApp           = "This works when you open Fazai from your Applications folder."
	startupApproval        = "macOS has it turned off. Turn it on here, then allow Fazai under Login Items in System Settings."
	startupElsewhere       = "Something you set up starts fazai. Remove it there to turn this off"
	startupOtherCopy       = "This starts another copy of fazai. Turn it off and on again to start this one"
)

// StartupNote explains a state that isn't simply on or off, "" for one that is.
func StartupNote(st autostart.State) string {
	about := func(s string) string {
		if st.Detail == "" {
			return s + "."
		}
		return s + ": " + st.Detail
	}
	switch st.Reason {
	case autostart.Unavailable:
		if st.Detail == "" {
			return startupNoApp
		}
		return startupUnavailable + " " + st.Detail
	case autostart.Approval:
		return startupApproval
	case autostart.Elsewhere:
		return about(startupElsewhere)
	case autostart.OtherCopy:
		return about(startupOtherCopy)
	}
	return ""
}

// StartupFailed is the system refusing.
func StartupFailed(err error) string { return "That didn't work: " + err.Error() }
