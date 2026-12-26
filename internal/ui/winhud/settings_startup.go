package winhud

import (
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
)

// The switch to start at login in the settings window of Windows and macOS. It acts at once, like
// the voices' buttons: see settings.Startup.

func addStartupControls(add func(ctlID, ctlKind, string)) {
	add(ctlStartHeading, kindHeading, copybook.Text(copybook.SetupStartupTitle))
	add(ctlStart, kindCheck, copybook.Text(copybook.StartupSwitch))
	add(ctlStartHint, kindText, copybook.Text(copybook.StartupSwitchHint))
	add(ctlStartNote, kindText, "")
}

// startupStates adds what the switch shows; nil hides it all.
func startupStates(m map[ctlID]ctlState, s *settings.Startup) {
	var v settings.StartupView
	if s != nil {
		v = s.View()
	}
	m[ctlStartHeading] = ctlState{hidden: s == nil}
	m[ctlStart] = ctlState{hidden: s == nil, disabled: !v.Enabled, checked: v.On}
	m[ctlStartHint] = ctlState{hidden: s == nil}
	m[ctlStartNote] = ctlState{text: v.Note, setText: true, hidden: v.Note == ""}
}

// startupClick is the switch being used; it reports whether id is it.
func startupClick(s *settings.Startup, id ctlID, on bool) bool {
	if id != ctlStart || s == nil {
		return false
	}
	s.Set(on)
	return true
}
