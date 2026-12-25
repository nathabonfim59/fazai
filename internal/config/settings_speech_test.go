package config

import (
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

func TestValidateSpeech(t *testing.T) {
	d := core.DefaultSettings()
	if d.SpeakSteps || d.SpeakReplies || d.SpeakEngine != core.SpeakNone {
		t.Errorf("speech is on by default: %+v", d)
	}
	ok := d
	ok.SpeakEngine, ok.SpeakSpeed, ok.SpeakVolume, ok.SpeakVoicePT = core.SpeakSystem, 120, 100, "RHVoice Letícia"
	if err := Validate(ok); err != nil {
		t.Error(err)
	}
	for field, mod := range map[string]func(*core.Settings){
		"speak_engine":   func(s *core.Settings) { s.SpeakEngine = "cloud" },
		"speak_speed":    func(s *core.Settings) { s.SpeakSpeed = 20 },
		"speak_volume":   func(s *core.Settings) { s.SpeakVolume = 101 },
		"speak_voice_en": func(s *core.Settings) { s.SpeakVoiceEN = "a\nb" },
		"speak_voice_pt": func(s *core.Settings) { s.SpeakVoicePT = strings.Repeat("x", 600) },
	} {
		s := d
		mod(&s)
		if err := Validate(s); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s: err = %v", field, err)
		}
	}
}
