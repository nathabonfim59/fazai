package winhud

import (
	"log/slog"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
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
		pressed: func(s settings.Shortcut, at uint32) {
			post("press a shortcut", func() {
				switch {
				case !h.fromUser(at):
				case s == settings.ShortcutTalk:
					h.pressTalk()
				default:
					h.prefs.post("toggle the prompt", h.prefs.prompt.toggle)
				}
			})
		},
		say: func(text string) { post("say why", func() { h.say(text) }) },
	})
}

// say shows a line in the capsule. UI thread.
func (h *HUD) say(text string) {
	if h.loop != nil {
		h.loop.apply(core.Event{Kind: core.EvNotice, Text: text})
	}
}

// How often a held talk shortcut is looked at, and for how long at most.
const (
	talkPoll = 25 * time.Millisecond
	talkMost = 10 * time.Minute
)

// pressTalk is the shortcut to talk. Windows doesn't say when a shortcut's key goes up, so while it
// is down fazai looks. It can't see the key in the window of a program run as administrator: that
// reads as a tap. A key still down is one press, however often it comes. UI thread.
func (h *HUD) pressTalk() {
	if h.talking {
		return
	}
	h.talk.press()
	c, _ := settings.ShortcutOf(settings.ShortcutTalk, h.loop.ctl.Settings().TalkShortcut, "")
	vk, ok := c.Code(shortcut.Windows)
	if !ok {
		return
	}
	h.talking = true
	go func() {
		for since := time.Now(); keyDownNow(uintptr(vk)) && time.Since(since) < talkMost; {
			time.Sleep(talkPoll)
		}
		if err := h.q.post(func() {
			h.talking = false
			h.talk.release()
		}); err != nil {
			slog.Debug("winhud: the talk shortcut went up", "err", err)
		}
	}()
}

// keyDownNow is whether a key is down, whatever window has the keyboard.
func keyDownNow(vk uintptr) bool {
	// ABI: GetAsyncKeyState(int) returns a SHORT, negative while the key is down.
	r, _ := call(procGetAsyncKeyState, vk)
	return int16(uint16(r)) < 0
}

var procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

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
