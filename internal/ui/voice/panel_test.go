package voice

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

// stubHost answers each call from its own channel, so a test decides the order.
type stubHost struct {
	status     map[core.SpeakEngine]error
	voices     []Voice
	hidden     int
	downloaded bool
	hold       chan struct{} // Status waits for it when set
	calls      chan string
	end        chan error // ends a download or a test
}

func (h *stubHost) Model() Model { return Model{Name: "M", Size: 100} }

func (h *stubHost) Status(ctx context.Context, e core.SpeakEngine) error {
	h.calls <- "status " + string(e)
	if h.hold != nil {
		<-h.hold
	}
	return h.status[e]
}

func (h *stubHost) Voices(context.Context, core.SpeakEngine) ([]Voice, int, error) {
	return h.voices, h.hidden, nil
}

func (h *stubHost) wait(ctx context.Context) error {
	select {
	case err := <-h.end:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *stubHost) Test(ctx context.Context, l Line) error {
	h.calls <- "test " + l.Lang
	return h.wait(ctx)
}

func (h *stubHost) Downloaded(context.Context) bool { return h.downloaded }

func (h *stubHost) Download(ctx context.Context, progress func(done, total int64)) error {
	h.calls <- "download"
	progress(40, 100)
	return h.wait(ctx)
}

func (h *stubHost) Remove(context.Context) error {
	h.calls <- "remove"
	return nil
}

type rig struct {
	*Panel
	t     *testing.T
	host  *stubHost
	queue chan func()
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, queue: make(chan func(), 16), host: &stubHost{
		status: map[core.SpeakEngine]error{}, calls: make(chan string, 16), end: make(chan error)}}
	r.Panel = NewPanel(r.host, func(fn func()) bool { r.queue <- fn; return true }, func() {})
	t.Cleanup(r.Close)
	return r
}

// step runs the next thing a goroutine reported.
func (r *rig) step() {
	r.t.Helper()
	select {
	case fn := <-r.queue:
		fn()
	case <-time.After(5 * time.Second):
		r.t.Fatal("nothing was reported")
	}
}

func (r *rig) called(want string) {
	r.t.Helper()
	select {
	case got := <-r.host.calls:
		if got != want {
			r.t.Fatalf("called %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		r.t.Fatalf("%q was not called", want)
	}
}

func (r *rig) quiet() {
	r.t.Helper()
	select {
	case got := <-r.host.calls:
		r.t.Fatalf("called %q, want nothing", got)
	default:
	}
}

func TestNothingIsAskedBeforeAnEngineIsShown(t *testing.T) {
	r := newRig(t)
	r.Show(core.SpeakNone)
	r.Look()
	r.quiet()
	if v := r.View(); v.Looking || v.Ready() {
		t.Errorf("view %+v", v)
	}
}

func TestShowListsVoicesOnce(t *testing.T) {
	r := newRig(t)
	r.host.voices = []Voice{{ID: "a", Lang: "en-US"}, {ID: "b", Lang: "pt_BR"}, {ID: "c", Lang: "EN"}, {ID: "d", Lang: "eno"}}
	r.host.hidden = 3
	r.Show(core.SpeakSystem)
	r.called("status system")
	if !r.View().Looking || r.View().Ready() {
		t.Errorf("while asking: %+v", r.View())
	}
	r.step()
	v := r.View()
	if v.Looking || !v.Ready() || v.Hidden != 3 || len(In(v.Voices, English)) != 2 || len(In(v.Voices, Portuguese)) != 1 {
		t.Errorf("answered: %+v", v)
	}
	r.Show(core.SpeakSystem)
	r.quiet()
}

// An answer about the engine shown before must not appear under the new one.
func TestLateAnswerIsDropped(t *testing.T) {
	r := newRig(t)
	r.host.hold = make(chan struct{})
	r.host.status[core.SpeakSystem] = errors.New("speech-dispatcher isn't installed")
	r.host.status[core.SpeakLocal] = fmt.Errorf("x: %w", ErrNotDownloaded)
	r.Show(core.SpeakSystem)
	r.called("status system")
	r.Show(core.SpeakLocal)
	r.called("status local")
	close(r.host.hold)
	r.step()
	r.step()
	if v := r.View(); v.Problem != "" || !v.NotDownloaded || !v.Looked || v.Ready() {
		t.Errorf("view %+v", v)
	}
}

func TestDownloadOnlyOnRequest(t *testing.T) {
	r := newRig(t)
	r.host.status[core.SpeakLocal] = ErrNotDownloaded
	r.Show(core.SpeakLocal)
	r.called("status local")
	r.step()
	r.quiet()

	r.Download()
	r.Download() // a second press changes nothing
	r.called("download")
	r.step()
	if v := r.View(); !v.Downloading || v.Done != 40 || v.Total != 100 {
		t.Fatalf("progress: %+v", v)
	}
	// It goes on while another engine is looked at.
	r.Show(core.SpeakSystem)
	r.called("status system")
	r.step()
	if !r.View().Downloading {
		t.Fatal("another engine ended the download")
	}
	r.Show(core.SpeakLocal)
	r.called("status local")
	r.step()

	r.host.status[core.SpeakLocal], r.host.downloaded = nil, true
	r.host.end <- nil
	r.step()
	r.called("status local")
	r.step()
	if v := r.View(); v.Downloading || !v.Downloaded || !v.Ready() || v.ModelErr != "" {
		t.Errorf("downloaded: %+v", v)
	}
}

func TestDownloadCancelAndFailure(t *testing.T) {
	r := newRig(t)
	r.host.status[core.SpeakLocal] = ErrNotDownloaded
	r.Show(core.SpeakLocal)
	r.called("status local")
	r.step()

	r.Download()
	r.called("download")
	r.step()
	r.CancelDownload()
	if !r.View().Cancelling {
		t.Error("not cancelling")
	}
	r.step()
	if v := r.View(); v.Downloading || v.Cancelling || v.ModelErr != "" {
		t.Errorf("cancelled: %+v", v)
	}
	r.called("status local")
	r.step()

	r.Download()
	r.called("download")
	r.step()
	r.host.end <- errors.New("the connection was lost")
	r.step()
	if v := r.View(); v.Downloading || v.ModelErr != "the connection was lost" {
		t.Errorf("failed: %+v", v)
	}
}

func TestOneTestAtATime(t *testing.T) {
	r := newRig(t)
	r.Show(core.SpeakSystem)
	r.called("status system")
	r.step()
	r.Test(Line{Engine: core.SpeakSystem, Lang: Portuguese})
	r.called("test pt")
	r.Test(Line{Engine: core.SpeakSystem, Lang: English})
	r.quiet()
	r.StopTest()
	r.step()
	if v := r.View(); v.Testing != "" || v.TestErr != "" {
		t.Errorf("stopped: %+v", v)
	}
	r.Test(Line{Engine: core.SpeakSystem, Lang: English})
	r.called("test en")
	r.host.end <- errors.New("no sound")
	r.step()
	if v := r.View(); v.TestErr != "no sound" || v.TestOf != English {
		t.Errorf("failed: %+v", v)
	}
}

func TestCloseEndsWorkSilently(t *testing.T) {
	r := newRig(t)
	r.Download()
	r.called("download")
	r.step()
	before := r.View()
	r.Close()
	r.step() // the cancelled download reports, and nothing listens
	if after := r.View(); after.Downloading != before.Downloading {
		t.Error("a closed panel changed")
	}
	r.Show(core.SpeakSystem)
	r.Download()
	r.quiet()
}
