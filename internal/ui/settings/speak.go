package settings

import (
	"cmp"
	"strconv"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// What a 0 in the settings means.
const (
	defaultSpeed  = 100
	defaultVolume = 80
)

// Speaks reports whether anything is read aloud. The other voice settings show only then.
func (f *Form) Speaks() bool { return f.SpeakSteps || f.SpeakReplies }

// SetSpeakEngine selects what reads aloud. A voice ID belongs to the engine that listed it, so a
// real switch clears both, and going back to the saved engine brings its saved voices back.
func (f *Form) SetSpeakEngine(e core.SpeakEngine) {
	if e == f.SpeakEngine {
		return
	}
	f.SpeakEngine, f.SpeakVoiceEN, f.SpeakVoicePT = e, "", ""
	if e == f.base.SpeakEngine {
		f.SpeakVoiceEN, f.SpeakVoicePT = f.base.SpeakVoiceEN, f.base.SpeakVoicePT
	}
}

// voiceOf is the draft's voice for lang.
func (f *Form) voiceOf(lang string) string {
	if lang == voice.Portuguese {
		return f.SpeakVoicePT
	}
	return f.SpeakVoiceEN
}

func (f *Form) setVoice(lang, id string) {
	if lang == voice.Portuguese {
		f.SpeakVoicePT = id
	} else {
		f.SpeakVoiceEN = id
	}
}

// Speed and Volume are the values of SpeedOptions and VolumeOptions.
func (f *Form) Speed() string  { return strconv.Itoa(cmp.Or(f.SpeakSpeed, defaultSpeed)) }
func (f *Form) Volume() string { return strconv.Itoa(cmp.Or(f.SpeakVolume, defaultVolume)) }

func (f *Form) SetSpeed(v string)  { f.SpeakSpeed = percent(v, defaultSpeed, f.base.SpeakSpeed) }
func (f *Form) SetVolume(v string) { f.SpeakVolume = percent(v, defaultVolume, f.base.SpeakVolume) }

// percent reads an option's value. The default stays 0 when it was saved as 0, so choosing it
// again leaves the form clean.
func percent(v string, def, saved int) int {
	n, err := strconv.Atoi(v)
	if err != nil || (n == def && saved == 0) {
		return 0
	}
	return n
}

// testLine is what the Test button of lang says, with the draft as it is.
func (f *Form) testLine(lang string) voice.Line {
	text := copybook.SettingsTestEnglish
	if lang == voice.Portuguese {
		text = copybook.SettingsTestPortuguese
	}
	return voice.Line{
		Engine: f.SpeakEngine, Text: copybook.Text(text), Lang: lang, Voice: f.voiceOf(lang),
		Speed: cmp.Or(f.SpeakSpeed, defaultSpeed), Volume: cmp.Or(f.SpeakVolume, defaultVolume),
	}
}

// voiceNote is the line under a voice list: that no voice speaks the language, or that the chosen
// one is gone. "" when all is well.
func voiceNote(v voice.View, lang, chosen string) string {
	if !v.Ready() {
		return ""
	}
	voices := voice.In(v.Voices, lang)
	if len(voices) == 0 {
		if lang == voice.Portuguese {
			return copybook.Text(copybook.SettingsVoiceNoPort)
		}
		return copybook.Text(copybook.SettingsVoiceNoEnglish)
	}
	if chosen == "" {
		return ""
	}
	for _, o := range voices {
		if o.ID == chosen {
			return ""
		}
	}
	return copybook.Text(copybook.SettingsVoiceGone)
}

// modelText is the local model's line, for each thing that can be going on with it.
func modelText(v voice.View, m voice.Model) string {
	switch {
	case v.Removing:
		return copybook.Text(copybook.SettingsSpeakRemoving)
	case v.Cancelling:
		return copybook.Text(copybook.SettingsSpeakCancelling)
	case v.Downloading:
		return copybook.SettingsSpeakDone(v.Done, v.Total)
	case v.Downloaded:
		return copybook.SettingsSpeakReadyWith(m.Licence)
	}
	return copybook.SettingsSpeakOffer(m.Size, m.Source, m.Licence)
}
