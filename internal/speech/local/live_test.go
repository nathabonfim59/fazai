package local

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// TestLive speaks with the real helper and model, into a file: nothing is played.
//
//	FAZAI_LIVE_SPEECH=1 FAZAI_VOICE_HELPER=…/fazai-voice FAZAI_VOICE_DIR=…/voices go test -run Live -v ./internal/speech/local
//
// FAZAI_VOICE_DIR is a voices folder with the model in it, as `fazai voice download` makes it.
func TestLive(t *testing.T) {
	if os.Getenv("FAZAI_LIVE_SPEECH") != "1" {
		t.Skip("set FAZAI_LIVE_SPEECH=1 to speak with the real model")
	}
	helper, voices := os.Getenv("FAZAI_VOICE_HELPER"), os.Getenv("FAZAI_VOICE_DIR")
	if helper == "" || voices == "" {
		t.Fatal("FAZAI_VOICE_HELPER and FAZAI_VOICE_DIR must be set")
	}
	model, err := NewModel(voices)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range model.files {
		if !model.intact(f) {
			t.Fatalf("%s isn't the file in the manifest", f.name)
		}
	}
	file := filepath.Join(t.TempDir(), "line.wav")
	e := NewWAV(helper, voices, file).(*engine)
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	speak := func(speed, volume int) (seconds float64, peak int) {
		t.Helper()
		begin := time.Now()
		if err := e.Speak(t.Context(), speech.Utterance{Text: "Opening the settings page", Lang: "en", Speed: speed, Volume: volume}); err != nil {
			t.Fatalf("%v (%s)", err, Detail(err))
		}
		took := time.Since(begin)
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
			t.Fatalf("not a sound file: %d bytes", len(data))
		}
		for i := 44; i+1 < len(data); i += 2 {
			peak = max(peak, int(int16(binary.LittleEndian.Uint16(data[i:]))))
		}
		seconds = float64(len(data)-44) / 2 / float64(binary.LittleEndian.Uint32(data[24:]))
		t.Logf("speed %d, volume %d: %.2f s of sound, peak %d, in %v", speed, volume, seconds, peak, took)
		return seconds, peak
	}
	normal, loud := speak(100, 100)
	if normal < 1 || normal > 5 || loud < 2000 {
		t.Errorf("%.2f s with a peak of %d doesn't sound like the line", normal, loud)
	}
	if fast, _ := speak(200, 100); fast > normal*0.55 || fast < normal*0.45 {
		t.Errorf("at double speed %.2f s instead of half of %.2f s", fast, normal)
	}
	if _, quiet := speak(100, 25); quiet < loud/5 || quiet > loud/3 {
		t.Errorf("at a quarter of the volume the peak is %d of %d", quiet, loud)
	}

	// A stop in the middle: an answer in time, no file, and the helper still works.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- e.Speak(t.Context(), line("This is a much longer line, which is stopped long before the model has made all of it, so nothing is left."))
	}()
	time.Sleep(100 * time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	begin := time.Now()
	if err := e.Stop(ctx); err != nil {
		t.Error(err)
	}
	t.Logf("stopped in %v", time.Since(begin))
	if err := <-done; !errors.Is(err, speech.ErrStopped) {
		t.Errorf("stopped line: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a stopped line left a file")
	}
	speak(100, 100)
	e.Rest()
	speak(100, 100)
}

// TestLiveDownload fetches the real model into FAZAI_VOICE_DIR, which it leaves there for TestLive.
func TestLiveDownload(t *testing.T) {
	if os.Getenv("FAZAI_LIVE_DOWNLOAD") != "1" {
		t.Skip("set FAZAI_LIVE_DOWNLOAD=1 to download the real model")
	}
	voices := os.Getenv("FAZAI_VOICE_DIR")
	if voices == "" {
		t.Fatal("FAZAI_VOICE_DIR must be set")
	}
	model, err := NewModel(voices)
	if err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	var last, total int64
	if err := model.Download(t.Context(), func(d, all int64) { last, total = d, all }); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d of %d bytes in %v", last, total, time.Since(begin))
	if last != total || model.Status() != nil {
		t.Errorf("not complete: %d of %d, %v", last, total, model.Status())
	}
}
