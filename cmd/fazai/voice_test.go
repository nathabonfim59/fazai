package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/health"
	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/speech/fake"
	"github.com/nathabonfim59/fazai/internal/speech/local"
)

// systemVoices stands in for the operating system's.
type systemVoices struct {
	speech.Engine
	status error
	hidden int
}

func (s systemVoices) Status(context.Context) error { return s.status }
func (s systemVoices) Voices(context.Context) ([]speech.Voice, int, error) {
	return []speech.Voice{{ID: "x/luciana", Name: "Luciana", Lang: "pt-BR"}}, s.hidden, nil
}

func voice(t *testing.T, c voiceCmd, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c.out = &out
	if c.dir == "" {
		c.dir = t.TempDir()
	}
	err := c.run(t.Context(), args)
	return out.String(), err
}

func TestVoiceList(t *testing.T) {
	out, err := voice(t, voiceCmd{system: systemVoices{hidden: 3}, helper: os.Args[0]}, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Local model\n  not ready: ", "System voices\n", "pt-BR   Luciana", "x/luciana", "3 voices aren't listed"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	out, err = voice(t, voiceCmd{system: systemVoices{status: errors.New("speech-dispatcher isn't installed")}}, "list")
	if err != nil || !strings.Contains(out, "not ready: speech-dispatcher isn't installed") || strings.Contains(out, "Luciana") {
		t.Errorf("%v in:\n%s", err, out)
	}
}

func TestVoiceArguments(t *testing.T) {
	for _, args := range [][]string{{}, {"test"}, {"list", "more"}, {"download", "--wav", "x"}, {"test", "--loud", "Hi"}, {"sing"}, {"remove", "all"}} {
		if _, err := voice(t, voiceCmd{}, args...); err == nil || !strings.Contains(err.Error(), "usage: fazai voice") {
			t.Errorf("%q: %v", args, err)
		}
	}
	if out, err := voice(t, voiceCmd{}, "help"); err != nil || out != voiceUsage {
		t.Errorf("help: %v\n%s", err, out)
	}
	if _, err := voice(t, voiceCmd{}, "test", "…"); err == nil || !strings.Contains(err.Error(), "nothing to say") {
		t.Errorf("nothing to say: %v", err)
	}
	if out, err := voice(t, voiceCmd{}, "remove"); err != nil || !strings.Contains(out, "removed") {
		t.Errorf("remove: %v %s", err, out)
	}
}

// Without the model a test says how to get it, and never fetches it by itself.
func TestVoiceTestWithoutModel(t *testing.T) {
	c := voiceCmd{helper: os.Args[0], dir: t.TempDir()}
	wav := filepath.Join(t.TempDir(), "out.wav")
	if _, err := voice(t, c, "test", "Hello", "--wav", wav); err == nil {
		t.Error("spoke without a model")
	}
	if entries, _ := os.ReadDir(c.dir); len(entries) != 0 {
		t.Errorf("the voices folder has %v", entries)
	}
}

// The whole way with the real helper and model, into a file. See internal/speech/local's TestLive.
func TestVoiceLive(t *testing.T) {
	if os.Getenv("FAZAI_LIVE_SPEECH") != "1" {
		t.Skip("set FAZAI_LIVE_SPEECH=1 to speak with the real model")
	}
	c := voiceCmd{helper: os.Getenv("FAZAI_VOICE_HELPER"), dir: os.Getenv("FAZAI_VOICE_DIR"), system: &fake.Engine{}}
	if c.helper == "" || c.dir == "" {
		t.Fatal("FAZAI_VOICE_HELPER and FAZAI_VOICE_DIR must be set")
	}
	wav := filepath.Join(t.TempDir(), "out.wav")
	if out, err := voice(t, c, "test", "Opening the settings page", "--wav", wav); err != nil || !strings.Contains(out, wav) {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := os.ReadFile(wav)
	if err != nil || len(data) < 48000 || binary.LittleEndian.Uint32(data[24:]) != 24000 {
		t.Errorf("%d bytes of sound, %v", len(data), err)
	}
	if out, err := voice(t, c, "list"); err != nil || !strings.Contains(out, local.ModelName) {
		t.Errorf("%v\n%s", err, out)
	}
}

// Doctor looks at speech only while it is on, and never fails because of it.
func TestDoctorSpeech(t *testing.T) {
	speechChecks := func(s core.Settings) (n int) {
		for _, p := range doctorChecker(s, failingWatcher{}).Probes {
			if slices.Contains(p.Checks, health.Speech) {
				n++
			}
		}
		return n
	}
	s := core.DefaultSettings()
	if n := speechChecks(s); n != 0 {
		t.Errorf("%d checks with speech off", n)
	}
	s.SpeakSteps = true
	if n := speechChecks(s); n != 1 {
		t.Errorf("%d checks with speech on", n)
	}
	for _, c := range []struct {
		name   string
		kind   core.SpeakEngine
		engine speech.Engine
		want   string
	}{
		{"none chosen", core.SpeakNone, nil, "warn  Speaking aloud     No voice engine is chosen"},
		{"not built in", core.SpeakLocal, nil, "warn  Speaking aloud     The chosen voice engine isn't available"},
		{"no model", core.SpeakLocal, systemVoices{status: local.ErrNotDownloaded, Engine: &fake.Engine{}}, `run "fazai voice download"`},
		{"ready", core.SpeakSystem, systemVoices{Engine: &fake.Engine{}}, "ok    Speaking aloud     Ready to speak"},
	} {
		var out bytes.Buffer
		ck := &health.Checker{Probes: []health.Probe{speechProbe(c.kind, func(core.SpeakEngine) speech.Engine { return c.engine })}}
		if err := doctor(t.Context(), &out, ck); err != nil || !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: %v\n%s", c.name, err, out.String())
		}
	}
}
