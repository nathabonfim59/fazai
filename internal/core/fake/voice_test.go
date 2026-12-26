package fake

import (
	"context"
	"errors"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

func TestVoiceDownload(t *testing.T) {
	ctx := context.Background()
	v := NewVoice()
	v.Tick = 0
	if err := v.Status(ctx, core.SpeakLocal); !errors.Is(err, voice.ErrNotDownloaded) {
		t.Errorf("before the download: %v", err)
	}
	if err := v.Status(ctx, core.SpeakSystem); err != nil {
		t.Errorf("system: %v", err)
	}
	var last int64
	if err := v.Download(ctx, func(done, total int64) { last = total - done }); err != nil || last != 0 {
		t.Errorf("download: %v, %d bytes left", err, last)
	}
	if err := v.Status(ctx, core.SpeakLocal); err != nil {
		t.Errorf("after the download: %v", err)
	}
	if err := v.Remove(ctx); err != nil || v.Downloaded(ctx) {
		t.Errorf("remove: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	v.Tick = 1 << 40
	if err := v.Download(stopped, func(int64, int64) {}); !errors.Is(err, context.Canceled) || v.Downloaded(ctx) {
		t.Errorf("cancelled: %v", err)
	}
}
