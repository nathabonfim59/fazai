//go:build linux

package settings

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/uitest/pagetest"
)

// voiceHost is the demo's, counting what it is asked and failing on request. It makes no sound.
type voiceHost struct {
	*fake.Voice
	asked, downloads atomic.Int32
	problem          atomic.Pointer[string]
}

func (h *voiceHost) Status(ctx context.Context, e core.SpeakEngine) error {
	h.asked.Add(1)
	if why := h.problem.Load(); why != nil {
		return errors.New(*why)
	}
	return h.Voice.Status(ctx, e)
}

func (h *voiceHost) Download(ctx context.Context, progress func(done, total int64)) error {
	h.downloads.Add(1)
	return h.Voice.Download(ctx, progress)
}

// TestLiveSettingsVoice drives the Voice group: nothing asked while it is off, no engine chosen by
// itself, a download that starts on its button only and can be cancelled, both voice lists, a test
// that can be stopped, an engine that fails and the way to the other one, and a save.
func TestLiveSettingsVoice(t *testing.T) {
	w := pagetest.New(t, style.WindowClass)
	ctl := newPickerCtl(t, core.DefaultSettings())
	h := &voiceHost{Voice: fake.NewVoice()}
	h.Tick = 500 * time.Millisecond // still running when Cancel is pressed, after the pictures
	p := New(ctl, w.Post, nil, nil, nil, h)
	t.Cleanup(p.Close)
	p.Open()
	w.Show(p.Root(), style.WindowCSS(false), style.ClassPanel)
	applyModels(p, core.AgentClaude, "", claudeModels()...)
	w.Settle()
	g := p.speak
	form := func() *Form { return p.st.form }
	scene := func(name string, targets ...gtk.Widgetter) {
		t.Helper()
		scrollIntoView(t, w, p, targets...)
		w.Capture(name)
	}

	scrollIntoView(t, w, p, g.steps, g.replies)
	w.Capture("settings-voice-off")
	if g.engineRow.Visible() || g.modelRow.Visible() || g.speedRow.Visible() || h.asked.Load() != 0 {
		t.Fatalf("while off: engine row %v, asked %d times", g.engineRow.Visible(), h.asked.Load())
	}

	g.steps.SetActive(true)
	w.Settle()
	requirePressed(t, "engine", g.engine, "")
	if !g.notChosen.Visible() || !g.speedRow.Visible() || h.asked.Load() != 0 {
		t.Errorf("turned on: asks for an engine %v, asked %d times", g.notChosen.Visible(), h.asked.Load())
	}
	scene("settings-voice-choose", g.engineRow)

	press(t, w, "the local model", g.engine, string(core.SpeakLocal))
	w.Until("the offer", g.download.IsVisible)
	if h.downloads.Load() != 0 {
		t.Fatal("choosing the model downloaded it")
	}
	scene("settings-voice-offer", g.modelRow)
	g.download.GrabFocus()
	activate(t, w, "Download", g.download)
	w.Until("progress", func() bool { return g.panel.View().Done > 0 })
	if !g.cancel.IsFocus() {
		t.Error("the focus didn't move from Download to Cancel")
	}
	scene("settings-voice-download", g.modelRow)
	activate(t, w, "Cancel", g.cancel)
	w.Until("the offer again", func() bool { return g.download.IsVisible() && !g.bar.IsVisible() })
	if g.modelErr.Visible() {
		t.Errorf("a cancelled download says %q", g.modelErr.Text())
	}
	h.Tick = 50 * time.Millisecond
	activate(t, w, "Download", g.download)
	w.Until("the model", g.listen.IsVisible)
	w.Until("a test to be possible", g.listen.IsSensitive)
	activate(t, w, "Test", g.listen)
	if g.listen.Label() != copybook.Text(copybook.SettingsVoiceStop) {
		t.Errorf("while testing the button says %q", g.listen.Label())
	}
	scene("settings-voice-local", g.modelRow)
	activate(t, w, "Stop", g.listen)
	w.Until("silence", func() bool { return g.panel.View().Testing == "" })

	broken := "the fazai-voice program isn't installed"
	h.problem.Store(&broken)
	g.panel.Look()
	w.Until("the problem", g.useSystem.IsVisible)
	requirePressed(t, "engine with a problem", g.engine, string(core.SpeakLocal))
	scene("settings-voice-problem", g.engineRow)
	h.problem.Store(nil)
	g.useSystem.GrabFocus()
	activate(t, w, "Use the system voice", g.useSystem)
	requirePressed(t, "engine", g.engine, string(core.SpeakSystem))
	w.Until("the voices", func() bool { return len(g.english.rows) == 7 && len(g.portuguese.rows) == 3 })
	w.Settle()
	if !g.engine.buttons[1].IsFocus() {
		t.Error("the focus didn't move to the chosen engine")
	}
	activate(t, w, "a voice", &g.english.rows[2].btn.Button)
	if form().SpeakVoiceEN != "rhvoice/Bdl" || !g.english.rows[2].btn.Active() || g.english.rows[0].btn.Active() {
		t.Errorf("chosen %q", form().SpeakVoiceEN)
	}
	scene("settings-voice-english", g.english.row)
	scene("settings-voice-portuguese", g.portuguese.row, g.hiddenRow)
	w.Style(style.WindowCSS(true)) // light
	scene("settings-voice-light", g.english.row)
	scene("settings-voice-end-light", g.speedRow, g.volumeRow)
	p.root.SetMarginEnd(p.root.Width() - maxPageMinW)
	w.Settle()
	scene("settings-voice-end-540-light", g.speedRow, g.volumeRow)
	requireUncut(t, p, g.engine, g.speed, g.volume)
	p.root.SetMarginEnd(0)

	p.onSave()
	if got := ctl.Controller.Settings(); !got.SpeakSteps || got.SpeakEngine != core.SpeakSystem || got.SpeakVoiceEN != "rhvoice/Bdl" {
		t.Errorf("saved %+v", got)
	}
	if minW, _, _, _ := p.root.Measure(gtk.OrientationHorizontal, -1); minW > maxPageMinW {
		t.Errorf("page minimum width %d, want at most %d", minW, maxPageMinW)
	}
}
