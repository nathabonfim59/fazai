package fake

import (
	"context"
	"sync"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// Voice is a voice.Host without voices: tests end by themselves in silence, and the download
// only counts. Nothing touches the network, the disk or the speakers.
type Voice struct {
	// Tick is the time between two steps of the download; a test takes ten.
	Tick time.Duration

	mu         sync.Mutex
	downloaded bool
}

var _ voice.Host = (*Voice)(nil)

// NewVoice returns the demo's voices, with no model downloaded yet.
func NewVoice() *Voice { return &Voice{Tick: 150 * time.Millisecond} }

const voiceSize = 65_051_091

func (*Voice) Model() voice.Model {
	return voice.Model{Name: "Phonon 31M", Source: "huggingface.co", Licence: "Apache 2.0", Size: voiceSize}
}

func (v *Voice) Status(ctx context.Context, engine core.SpeakEngine) error {
	if engine == core.SpeakLocal && !v.Downloaded(ctx) {
		return voice.ErrNotDownloaded
	}
	return nil
}

func (*Voice) Voices(_ context.Context, engine core.SpeakEngine) ([]voice.Voice, int, error) {
	if engine == core.SpeakLocal {
		return []voice.Voice{{ID: "phonon", Name: "Phonon 31M", Lang: "en-US"}}, 0, nil
	}
	return []voice.Voice{
		{ID: "rhvoice/Alan", Name: "Alan", Lang: "en-GB"},
		{ID: "rhvoice/Bdl", Name: "Bdl", Lang: "en-US"},
		{ID: "rhvoice/Slt", Name: "Slt", Lang: "en-US"},
		{ID: "espeak-ng/English (America)", Name: "English (America)", Lang: "en-US"},
		{ID: "espeak-ng/English (Great Britain)", Name: "English (Great Britain)", Lang: "en-GB"},
		{ID: "espeak-ng/English (Scotland)", Name: "English (Scotland)", Lang: "en-GB"},
		{ID: "rhvoice/Leticia-F123", Name: "Leticia-F123", Lang: "pt-BR"},
		{ID: "espeak-ng/Portuguese (Brazil)", Name: "Portuguese (Brazil)", Lang: "pt-BR"},
	}, 4, nil
}

func (v *Voice) Test(ctx context.Context, _ voice.Line) error { return v.sleep(ctx, 10*v.Tick) }

func (v *Voice) Downloaded(context.Context) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.downloaded
}

func (v *Voice) Download(ctx context.Context, progress func(done, total int64)) error {
	const steps = 40
	for i := range steps {
		if err := v.sleep(ctx, v.Tick); err != nil {
			return err
		}
		progress(voiceSize*int64(i+1)/steps, voiceSize)
	}
	v.set(true)
	return nil
}

func (v *Voice) Remove(context.Context) error {
	v.set(false)
	return nil
}

func (v *Voice) set(downloaded bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.downloaded = downloaded
}

func (*Voice) sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
