package winhud

import (
	"log/slog"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
)

// The HUD thread's side of the prompt: the overlay owns its visibility.

// promptSurface is the prompt as the overlay drives it. Unlike the settings it is for typing, so
// it takes the keyboard when it shows; keyHold says when it does after a guard.
type promptSurface struct {
	settingsSurface
	keys keyHold
	take func() // gives the shown window the keyboard, on its own thread
}

var _ surfaceOps = (*promptSurface)(nil)

func (s *promptSurface) setVisible(on bool) error {
	if !on {
		s.keys.hiding(uintptr(windows.GetForegroundWindow()) == s.hwnd)
	}
	if err := s.settingsSurface.setVisible(on); err != nil {
		return err
	}
	if on && s.keys.showing() {
		s.take()
	}
	return nil
}

func (s *promptSurface) setPassThrough(on bool) error {
	if on {
		s.keys.passing()
	}
	return s.settingsSurface.setPassThrough(on)
}

// addPrompt gives the settings thread the prompt. Call it before Run.
func (h *HUD) addPrompt() {
	post := func(what string, fn func()) {
		if err := h.q.post(fn); err != nil {
			slog.Debug("winhud: prompt", "change", what, "err", err)
		}
	}
	h.prefs.prompt = newPromptWindow(h.prefs, promptHost{
		present: func(hwnd uintptr) { post("show", func() { h.presentPrompt(hwnd) }) },
		dismiss: func() { post("close", func() { hideWindow(h.promptRef) }) },
		pressed: func(at uint32) {
			post("press the shortcut", func() {
				if h.fromUser(at) {
					h.prefs.post("toggle the prompt", h.prefs.prompt.toggle)
				}
			})
		},
		say: func(text string) {
			post("say why", func() {
				if h.loop != nil {
					h.loop.apply(core.Event{Kind: core.EvNotice, Text: text})
				}
			})
		},
	})
}

// fromUser reports input that can't be fazai's own: no guard holds and it is from after the last
// one's edge. UI thread.
func (h *HUD) fromUser(at uint32) bool {
	if h.loop == nil {
		return false
	}
	h.loop.checkGuard()
	return h.ov.inputAllowed() && stampTime(h.plat.inputClock(), at) > h.loop.inputSince
}

// presentPrompt registers the prompt before its first show and brings it up with the keyboard, or
// as soon as the guards allow. UI thread.
func (h *HUD) presentPrompt(hwnd uintptr) {
	if h.promptRef == nil {
		s := &promptSurface{settingsSurface: settingsSurface{hwnd}, take: func() {
			h.prefs.post("give the prompt the keyboard", h.prefs.prompt.activate)
		}}
		ref, err := h.ov.register(roleWindow, s)
		if err != nil {
			slog.Warn("winhud: guard the prompt", "err", err)
			return
		}
		h.promptRef, h.promptWin = ref, s
	}
	h.promptWin.keys.want()
	if h.promptRef.intended && h.promptRef.shownNow() {
		h.promptWin.take()
		return
	}
	if err := h.promptRef.setIntended(true); err != nil {
		slog.Warn("winhud: show the prompt", "err", err)
	}
}
