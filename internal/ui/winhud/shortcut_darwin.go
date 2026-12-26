package winhud

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
)

// hotKeyOps is a cocoa.HotKey.
type hotKeyOps interface{ Close() error }

// macKey is a chord as macOS takes it. A code is a place on the keyboard, named after a US one: on
// another layout a letter's shortcut is the key where the US has it.
func macKey(c shortcut.Chord) (cocoa.Key, bool) {
	code, ok := c.Code(shortcut.Mac)
	k := cocoa.Key{Code: code}
	for _, m := range []struct {
		on  bool
		bit uint32
	}{{c.Ctrl, cocoa.ModControl}, {c.Alt, cocoa.ModOption}, {c.Shift, cocoa.ModShift}, {c.Super, cocoa.ModCommand}} {
		if m.on {
			k.Mods |= m.bit
		}
	}
	return k, ok
}

// macChords takes the user's shortcuts from macOS. Main thread.
type macChords struct {
	h    *HUD
	held map[int]hotKeyOps
}

func (m *macChords) registerChord(id int, c shortcut.Chord) error {
	k, ok := macKey(c)
	if !ok {
		return errors.New("winhud: no such key on a Mac")
	}
	if m.h.host.shortcutTaken(k) {
		return shortcut.ErrSystem // both would act on it: macOS keeps its own
	}
	key, err := m.h.host.newHotKey(k, func(up bool, at uint64, own bool) { m.h.pressed(settings.Shortcut(id), up, at, own) })
	if errors.Is(err, cocoa.ErrTaken) {
		return shortcut.ErrTaken
	}
	if err != nil {
		return err
	}
	m.held[id] = key
	return nil
}

func (m *macChords) unregisterChord(id int) error {
	if m.held[id] == nil {
		return nil
	}
	if err := m.held[id].Close(); err != nil {
		return err
	}
	delete(m.held, id)
	return nil
}

// startShortcuts takes the shortcuts. Without them the menu bar item and "fazai ctl" do the same,
// so the capsule only says what is wrong.
func (h *HUD) startShortcuts() {
	h.keys.follow(h.prefs.ctl.Settings())
	texts, failed := h.keys.uses(shortcut.Mac)
	for i, text := range texts {
		if failed[i] {
			h.say(text)
			return
		}
	}
}

// say shows a line in the capsule.
func (h *HUD) say(text string) { h.loop.apply(core.Event{Kind: core.EvNotice, Text: text}) }

// pressed is one of the shortcuts, down or up. Letting go is only for the one to talk, and always
// counts: it can end what fazai hears, never start it.
func (h *HUD) pressed(s settings.Shortcut, up bool, at uint64, own bool) {
	if up {
		if s == settings.ShortcutTalk && !own {
			h.later("let go of the talk shortcut", h.talk.release)
		}
		return
	}
	if !h.fromUser(at, own) {
		return
	}
	if s == settings.ShortcutTalk {
		h.later("talk", h.talk.press)
		return
	}
	h.later("toggle the prompt", func() {
		if h.prompt.isOpen() {
			h.prompt.close()
		} else {
			h.prompt.open()
		}
	})
}

// fromUser reports input that is the user's: not injected by fazai, not from before the last
// guard edge, and with no guard now. Main thread, once the loop exists.
func (h *HUD) fromUser(at uint64, own bool) bool {
	if own {
		return false
	}
	h.loop.checkGuard()
	return h.ov.inputAllowed() && at > h.loop.inputSince
}

// later runs fn in the next pass.
func (h *HUD) later(what string, fn func()) {
	if err := h.q.post(fn); err != nil {
		slog.Debug("winhud: too late", "to", what, "err", err)
	}
}

// macPageKeys are the paging shortcuts as macOS takes them.
var macPageKeys = [pageKeys]cocoa.Key{
	pageKeyPrevious: mustMacKey("ctrl+alt+pageup"),
	pageKeyNext:     mustMacKey("ctrl+alt+pagedown"),
}

func mustMacKey(s string) cocoa.Key {
	k, ok := macKey(shortcut.Must(s))
	if !ok {
		panic("winhud: no key for " + s)
	}
	return k
}

var _ pageKeyOps = (*macPanel)(nil)

func (m *macPanel) registerPageKey(k pageKey) error {
	if m.in == nil {
		return errors.New("winhud: this panel takes no input")
	}
	if k >= pageKeys {
		return fmt.Errorf("winhud: no paging shortcut %d", k)
	}
	if m.keys[k] != nil {
		return nil
	}
	key, err := m.plat.host.newHotKey(macPageKeys[k], func(up bool, at uint64, own bool) {
		if up || own || m.in == nil {
			return
		}
		m.in(pointerPageKey, int(k), 0, uint32(at))
		m.plat.host.signal()
	})
	if err != nil {
		return err
	}
	m.keys[k] = key
	return nil
}

func (m *macPanel) unregisterPageKey(k pageKey) error {
	if k >= pageKeys || m.keys[k] == nil {
		return nil
	}
	if err := m.keys[k].Close(); err != nil {
		return err
	}
	m.keys[k] = nil
	return nil
}

var _ answerKeyOps = (*macPanel)(nil)

func (m *macPanel) registerAnswerKey(k answerKey) error {
	if m.in == nil {
		return errors.New("winhud: this panel takes no input")
	}
	if k >= answerKeys {
		return fmt.Errorf("winhud: no shortcut %d for an answer", k)
	}
	if m.answers[k] != nil {
		return nil
	}
	c, ok := macKey(answerBindings[k].chord)
	if !ok {
		return errors.New("winhud: no such key on a Mac")
	}
	if m.plat.host.shortcutTaken(c) {
		return shortcut.ErrSystem
	}
	key, err := m.plat.host.newHotKey(c, func(up bool, at uint64, own bool) {
		if up || own || m.in == nil {
			return
		}
		m.in(pointerAnswerKey, int(k), 0, uint32(at))
		m.plat.host.signal()
	})
	if err != nil {
		return err
	}
	m.answers[k] = key
	return nil
}

func (m *macPanel) unregisterAnswerKey(k answerKey) error {
	if k >= answerKeys || m.answers[k] == nil {
		return nil
	}
	if err := m.answers[k].Close(); err != nil {
		return err
	}
	m.answers[k] = nil
	return nil
}
