//go:build windows

package winhud

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

func newVoicePrefs(t *testing.T) (*prefsRig, *testVoices) {
	t.Helper()
	host := newTestVoices()
	return newPrefsRigWith(t, func(w *settingsWindow) { w.voices = host }), host
}

// clicks is press as part of a click of the user's.
func (r *prefsRig) clicks(t *testing.T, id ctlID) {
	t.Helper()
	r.on(t, func() { r.w.real = true })
	r.press(t, id)
	r.on(t, func() { r.w.real = false })
}

func (r *prefsRig) usable(id ctlID) func() bool {
	return func() bool { return usable(r.w.view.ctls[id]) }
}

func TestSettingsWindowVoices(t *testing.T) {
	r, host := newVoicePrefs(t)
	r.on(t, func() { settingsClick(r.w.model, ctlSpeakSteps, true); r.w.refresh() })
	r.press(t, pickSystem)
	r.eventually(t, "the voices", r.usable(ctlVoiceENTest))
	const lbGetCount = 0x018B
	list := r.ctlHandle(t, ctlVoicePT)
	r.on(t, func() {
		if n := sendMsg(r.w.view.ctls[ctlVoiceEN], lbGetCount, 0, 0); n != 7 {
			t.Errorf("%d English rows", n)
		}
		if n := sendMsg(list, lbGetCount, 0, 0); n != 3 {
			t.Errorf("%d Portuguese rows", n)
		}
		sendMsg(list, lbSetCurSel, 2, 0)
		sendMsg(r.w.view.body, wmCommand, uintptr(ctlVoicePT)|lbnSelChange<<16, list)
		if got := r.w.model.View().Form.SpeakVoicePT; got != "espeak-ng/Portuguese (Brazil)" {
			t.Errorf("draft voice %q", got)
		}
	})
	r.clicks(t, ctlVoicePTTest)
	r.eventually(t, "Stop", func() bool { return windowTextOf(r.w.view.ctls[ctlVoicePTTest]) == "Stop" })
	r.on(t, func() { r.w.close() })
	r.eventually(t, "closing the window to silence it", func() bool { return host.called("silence") == 1 })
}

// Only the user's own click fetches the model.
func TestSettingsWindowOnlyTheUserDownloads(t *testing.T) {
	r, host := newVoicePrefs(t)
	r.on(t, func() { settingsClick(r.w.model, ctlSpeakSteps, true); r.w.refresh() })
	r.press(t, pickLocal)
	r.eventually(t, "the offer", r.usable(ctlSpeakDownload))
	download := r.ctlHandle(t, ctlSpeakDownload)
	never := func(what string) {
		t.Helper()
		r.on(t, func() {})
		if host.called("download") != 0 {
			t.Fatalf("%s downloaded the model", what)
		}
	}
	r.press(t, ctlSpeakDownload)
	never("a click no input is behind")
	sendMsg(download, bmClick, 0, 0) // as another program does
	never("another thread's message")
	r.guarded.Store(true)
	r.clicks(t, ctlSpeakDownload)
	never("a click under a guard")
	r.guarded.Store(false)

	r.on(t, func() { setFocus(download) })
	if ok, lastErr := call(procPostMessageW, download, wmKeyDown, vkReturn, 0); ok == 0 {
		t.Fatal(lastErr)
	}
	r.eventually(t, "the progress", func() bool { return windowTextOf(r.w.view.ctls[ctlSpeakModelText]) == "13 of 65 MB" })
	r.on(t, func() {
		if id := r.w.view.ids[getFocus()]; id != ctlSpeakCancel {
			t.Errorf("the keyboard went to %d, want Cancel", id)
		}
	})
	host.end <- nil
	r.eventually(t, "the model", r.usable(ctlSpeakTest))
	next := r.ctl.Settings()
	if next.SpeakEngine != core.SpeakNone {
		t.Error("downloading saved the draft")
	}
}
