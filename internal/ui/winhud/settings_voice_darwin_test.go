package winhud

import (
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

func newVoiceRig(t *testing.T) (*macRig, *fakeForm, *testVoices) {
	t.Helper()
	m, host := newFakeMac(), newTestVoices()
	h := newHUD(m, Options{})
	h.SetVoice(host)
	r := startMacRig(t, m, h, newMacCtl())
	r.h.Show("window")
	r.until("the settings window", func() bool { return len(m.forms) == 1 && m.forms[0].visible })
	return r, m.forms[0], host
}

func (r *macRig) shows(f *fakeForm, id ctlID) func() bool {
	return func() bool {
		s := f.states[int(id)]
		return !s.Hidden && !s.Disabled
	}
}

func TestMacVoices(t *testing.T) {
	r, f, host := newVoiceRig(t)
	r.use(f, ctlSpeakSteps)
	r.use(f, pickSystem)
	r.until("the voices", r.shows(f, ctlVoiceENTest))
	r.main(func() {
		if en := f.voices[ctlVoiceEN]; len(en.rows) != 7 || en.selected != 0 {
			t.Errorf("the English list is %+v", en)
		}
		if name := f.ctls[int(ctlVoicePT)].Name; name != "Portuguese voice" {
			t.Errorf("the Portuguese list is called %q", name)
		}
		f.ev.Pick(int(ctlVoiceEN), 2, r.real())
	})
	r.idle()
	r.main(func() {
		if f.voices[ctlVoiceEN].selected != 2 || f.voices[ctlVoicePT].selected != 0 {
			t.Errorf("picked %+v", f.voices)
		}
	})
	r.use(f, ctlVoiceENTest)
	r.until("the test", func() bool { return host.called("test en rhvoice/Bdl") == 1 })
	r.main(func() { f.ev.Close() })
	r.until("closing the window to silence it", func() bool { return host.called("silence") == 1 })
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}

// Only the user's own click fetches the model: not fazai's input, and not an action without one.
func TestMacOnlyTheUserDownloads(t *testing.T) {
	r, f, host := newVoiceRig(t)
	r.use(f, ctlSpeakSteps)
	r.use(f, pickLocal)
	r.until("the offer", r.shows(f, ctlSpeakDownload))
	own := r.real()
	own.Own = true
	for what, by := range map[string]cocoa.Action{"no click": {}, "fazai's click": own} {
		r.main(func() { f.use(ctlSpeakDownload, by) })
		r.idle()
		if host.called("download") != 0 {
			t.Fatalf("%s downloaded the model", what)
		}
	}
	r.main(func() { f.focus = int(ctlSpeakDownload) })
	r.use(f, ctlSpeakDownload)
	r.until("the progress", func() bool { return f.states[int(ctlSpeakModelText)].Text == "13 of 65 MB" })
	r.main(func() {
		if f.focus != int(ctlSpeakCancel) {
			t.Errorf("the keyboard went to %d, want Cancel", f.focus)
		}
	})
	host.end <- nil
	r.until("the model", r.shows(f, ctlSpeakTest))
	// Between turns assistive technology may test it; during one nothing without a click does.
	r.ctl.set(func(st *core.Status) { st.State = core.StateThinking })
	r.main(func() { f.use(ctlSpeakTest, cocoa.Action{}) })
	r.idle()
	if host.called("test en ") != 0 {
		t.Error("a test without a click played during a turn")
	}
	r.main(func() {
		if s := f.states[int(ctlSpeakLocalHint)]; !strings.Contains(s.Text, "downloaded once") {
			t.Errorf("the local model is explained as %q", s.Text)
		}
	})
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}
