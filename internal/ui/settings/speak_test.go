package settings

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

func spoken() core.Settings {
	s := core.DefaultSettings()
	s.SpeakSteps, s.SpeakReplies = true, true
	s.SpeakEngine, s.SpeakVoiceEN, s.SpeakVoicePT = core.SpeakSystem, "a/en", "a/pt"
	s.SpeakSpeed, s.SpeakVolume = 125, 60
	return s
}

func TestVoiceSettingsRoundTrip(t *testing.T) {
	f := newForm(spoken())
	if got, err := f.settings(); err != nil || got != spoken() || f.Dirty() {
		t.Fatalf("hydrated %+v (%v), dirty %v", got, err, f.Dirty())
	}
	ctl := &spyUpdater{}
	f = newForm(core.DefaultSettings())
	if f.Speaks() || f.SpeakEngine != core.SpeakNone {
		t.Error("reading aloud is on, or an engine is chosen, by default")
	}
	f.SpeakSteps, f.SpeakReplies = true, true
	f.SetSpeakEngine(core.SpeakSystem)
	f.setVoice(voice.English, "a/en")
	f.setVoice(voice.Portuguese, "a/pt")
	f.SetSpeed("125")
	f.SetVolume("60")
	if err := f.save(ctl, nil); err != nil || ctl.got != spoken() {
		t.Errorf("saved %+v (%v), want %+v", ctl.got, err, spoken())
	}
}

// Turning it on with no engine is a valid draft: the page asks for one and picks none.
func TestTurningOnChoosesNoEngine(t *testing.T) {
	ctl := &spyUpdater{}
	f := newForm(core.DefaultSettings())
	f.SpeakSteps = true
	if err := f.save(ctl, nil); err != nil || ctl.got.SpeakEngine != core.SpeakNone || !ctl.got.SpeakSteps {
		t.Errorf("saved %+v (%v)", ctl.got, err)
	}
}

func TestVoicesBelongToTheirEngine(t *testing.T) {
	f := newForm(spoken())
	f.SetSpeakEngine(core.SpeakSystem)
	if f.voiceOf(voice.English) != "a/en" {
		t.Error("choosing the same engine cleared its voice")
	}
	f.SetSpeakEngine(core.SpeakLocal)
	if f.SpeakVoiceEN != "" || f.SpeakVoicePT != "" {
		t.Errorf("the local model kept %q and %q", f.SpeakVoiceEN, f.SpeakVoicePT)
	}
	f.SetSpeakEngine(core.SpeakSystem)
	if f.Dirty() {
		t.Error("going back to the saved engine left the form dirty")
	}
}

func TestDefaultSpeedAndVolumeStayClean(t *testing.T) {
	f := newForm(core.DefaultSettings())
	if f.Speed() != "100" || f.Volume() != "80" {
		t.Errorf("shown %s and %s", f.Speed(), f.Volume())
	}
	f.SetSpeed("150")
	f.SetVolume("40")
	if !f.Dirty() {
		t.Error("not dirty")
	}
	f.SetSpeed("100")
	f.SetVolume("80")
	if f.Dirty() {
		t.Error("the defaults chosen again are a change")
	}
	l := f.testLine(voice.Portuguese)
	if l.Speed != 100 || l.Volume != 80 || l.Lang != voice.Portuguese || l.Text != copybook.Text(copybook.SettingsTestPortuguese) {
		t.Errorf("test line %+v", l)
	}
}

// A voice picked here never pairs with an engine picked elsewhere.
func TestRebaseKeepsEngineAndVoiceTogether(t *testing.T) {
	f := newForm(spoken())
	fresh := spoken()
	fresh.SpeakEngine, fresh.SpeakVoiceEN, fresh.SpeakVoicePT = core.SpeakLocal, "", ""
	fresh.SpeakVolume = 100
	f.setVoice(voice.English, "b/en")
	f.rebase(fresh)
	if f.SpeakEngine != core.SpeakSystem || f.SpeakVoiceEN != "b/en" || f.SpeakVolume != 100 {
		t.Errorf("edited: %q %q %d", f.SpeakEngine, f.SpeakVoiceEN, f.SpeakVolume)
	}
	f = newForm(spoken())
	f.rebase(fresh)
	if f.Dirty() {
		t.Error("an untouched form didn't follow")
	}
}

func TestVoiceNote(t *testing.T) {
	v := voice.View{Engine: core.SpeakSystem, Looked: true, Voices: []voice.Voice{{ID: "a", Lang: "en-US"}}}
	for _, tc := range []struct {
		lang, chosen string
		want         copybook.Key
	}{
		{voice.English, "", ""},
		{voice.English, "a", ""},
		{voice.English, "gone", copybook.SettingsVoiceGone},
		{voice.Portuguese, "", copybook.SettingsVoiceNoPort},
	} {
		want := ""
		if tc.want != "" {
			want = copybook.Text(tc.want)
		}
		if got := voiceNote(v, tc.lang, tc.chosen); got != want {
			t.Errorf("%s %q: %q, want %q", tc.lang, tc.chosen, got, want)
		}
	}
	if got := voiceNote(voice.View{Looking: true}, voice.English, "a"); got != "" {
		t.Errorf("while looking: %q", got)
	}
}

func TestModelText(t *testing.T) {
	m := voice.Model{Name: "Phonon 31M", Source: "huggingface.co", Licence: "Apache 2.0", Size: 65_051_091}
	for want, v := range map[string]voice.View{
		"65 MB from huggingface.co. English only. Apache 2.0 licence.": {NotDownloaded: true},
		"13 of 65 MB": {Downloading: true, Done: 13_000_000, Total: m.Size},
		"On this computer. English only: answers in Portuguese aren't read. Apache 2.0 licence.": {Downloaded: true},
		"Cancelling…":         {Downloading: true, Cancelling: true},
		"Removing the model…": {Removing: true, Downloaded: true},
	} {
		if got := modelText(v, m); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
