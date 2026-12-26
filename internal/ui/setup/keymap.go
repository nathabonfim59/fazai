package setup

import "github.com/nathabonfim59/fazai/internal/ui/copybook"

// Keymap is what a compositor's user pastes into its configuration to get fazai's shortcuts, and
// the text around it. Binds holds the active lines of the file in packaging, byte for byte — the
// test pins that — and fazai never reads them back.
type Keymap struct {
	Title, Intro, Talk, Type copybook.Key
	Hold                     copybook.Key // how to talk while the keys are down, "" where it can't be done
	Copy                     copybook.Key // the copy button's accessible name
	Binds                    string
}

var niriKeymap = Keymap{
	Title: copybook.SetupBindsTitle, Intro: copybook.SetupBindsIntro,
	Talk: copybook.SetupBindsTalk, Type: copybook.SetupBindsType, Copy: copybook.SetupA11yCopyBinds,
	Binds: `Mod+Alt+Space hotkey-overlay-title="fazai: talk" { spawn "fazai" "ctl" "talk"; }
Mod+Alt+Return hotkey-overlay-title="fazai: type" { spawn "fazai" "ctl" "show" "hud"; }
`}

var swayKeymap = Keymap{
	Title: copybook.SetupSwayBindsTitle, Intro: copybook.SetupSwayBindsIntro,
	Talk: copybook.SetupSuperTalk, Type: copybook.SetupSuperType, Hold: copybook.SetupBindsHold, Copy: copybook.SetupA11yCopySway,
	Binds: `bindsym Mod4+Mod1+space exec fazai ctl talk
bindsym Mod4+Mod1+Return exec fazai ctl show hud
`}

var hyprlandKeymap = Keymap{
	Title: copybook.SetupHyprlandBindsTitle, Intro: copybook.SetupHyprlandBindsIntro,
	Talk: copybook.SetupSuperTalk, Type: copybook.SetupSuperType, Hold: copybook.SetupBindsHold, Copy: copybook.SetupA11yCopyHyprland,
	Binds: `hl.bind("SUPER + ALT + space", hl.dsp.exec_cmd("fazai ctl talk"))
hl.bind("SUPER + ALT + Return", hl.dsp.exec_cmd("fazai ctl show hud"))
`}

var hyprlandOldKeymap = Keymap{
	Title: copybook.SetupHyprlandBindsTitle, Intro: copybook.SetupHyprlandOldBindsIntro,
	Talk: copybook.SetupSuperTalk, Type: copybook.SetupSuperType, Hold: copybook.SetupBindsHold, Copy: copybook.SetupA11yCopyHyprland,
	Binds: `bind = SUPER ALT, space, exec, fazai ctl talk
bind = SUPER ALT, Return, exec, fazai ctl show hud
`}

// KeymapFor is the keymap of a compositor as compositor.Find names it; niri's for one it doesn't
// know. exists tells which files the user has, under the configuration directory: Hyprland reads
// hyprland.lua, and the versions before it only hyprland.conf.
func KeymapFor(compositor string, exists func(file string) bool) Keymap {
	switch compositor {
	case "sway":
		return swayKeymap
	case "hyprland":
		if !exists("hypr/hyprland.lua") && exists("hypr/hyprland.conf") {
			return hyprlandOldKeymap
		}
		return hyprlandKeymap
	}
	return niriKeymap
}
