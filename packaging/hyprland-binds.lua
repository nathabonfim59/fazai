-- fazai key bindings for Hyprland with its configuration in Lua (0.55 and newer) — add them to
-- ~/.config/hypr/hyprland.lua. Hyprland reads the file again when you save it.
--
-- These are only suggested defaults — pick combinations that are unused in your own config.

-- Press to start listening (the HUD capsule appears and shows live words), press again to stop and
-- send.
hl.bind("SUPER + ALT + space", hl.dsp.exec_cmd("fazai ctl talk"))

-- Type a request instead of speaking: opens the HUD in text mode.
hl.bind("SUPER + ALT + Return", hl.dsp.exec_cmd("fazai ctl show hud"))

-- Hold to talk: use these two in place of the first one. Before Hyprland 0.57, let go of Space
-- before Super and Alt: otherwise the second one doesn't run, and fazai goes on listening.
-- hl.bind("SUPER + ALT + space", hl.dsp.exec_cmd("fazai ctl talk start"))
-- hl.bind("SUPER + ALT + space", hl.dsp.exec_cmd("fazai ctl talk stop"), { release = true })

-- Optional: cancel the current turn from the compositor. Esc inside the HUD does the same while it
-- has keyboard focus.
-- hl.bind("SUPER + SHIFT + Escape", hl.dsp.exec_cmd("fazai ctl cancel"))
