package winhud

import (
	"errors"
	"log/slog"
	"sync"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
)

var (
	errPagesOff = errors.New("“Custom HTML screens” is off in fazai's settings")
	errStarting = errors.New("fazai is still starting")
	errNoEngine = errors.New("this build of fazai has no web engine")
)

// stageHost is core.Stage for the HUD. It exists before Run: what is asked for waits in the HUD's
// queue.
type stageHost struct {
	post  func(func()) error
	inbox *kit.Inbox
	err   error // why nothing can ever be drawn
	web   webEngine

	mu       sync.Mutex
	settings func() core.Settings // nil until the loop started

	views *nativeStage // UI thread; nil before Run and once the HUD closes
}

var _ core.Stage = (*stageHost)(nil)

func newStageHost(post func(func()) error, err error, web webEngine) *stageHost {
	h := &stageHost{post: post, err: err, web: web}
	h.inbox = kit.NewInbox(func(fn func()) bool { return post(fn) == nil })
	return h
}

// ShowView queues v. A view that can't be drawn after all is logged and reported to its plugin
// as closed.
func (h *stageHost) ShowView(v core.View) error {
	if h.err != nil {
		return h.err
	}
	if v.HTML != "" {
		if err := h.pageError(); err != nil {
			return err
		}
	}
	if !h.inbox.Show(v, h.show) {
		return errQueueClosed
	}
	return nil
}

// pageError says why a plugin's own page can't be shown. The first page gets the engine ready,
// which takes a moment here instead of on the UI thread.
func (h *stageHost) pageError() error {
	h.mu.Lock()
	settings := h.settings
	h.mu.Unlock()
	switch {
	case settings == nil:
		return errStarting
	case !settings().AllowHTML:
		return errPagesOff
	case h.web == nil:
		return errNoEngine
	}
	return h.web.Load()
}

// start has views drawn by st from here on.
func (h *stageHost) start(st *nativeStage, settings func() core.Settings) {
	h.mu.Lock()
	h.settings = settings
	h.mu.Unlock()
	h.views = st
}

func (h *stageHost) show(v core.View) {
	if h.views == nil {
		return
	}
	// The setting may have been turned off since.
	if v.HTML != "" && !h.settings().AllowHTML {
		h.inbox.Emit(kit.Refused(v))
		return
	}
	if err := h.views.show(v); err != nil {
		slog.Warn("winhud: a plugin's view can't be shown", "plugin", v.Plugin, "err", err)
		h.inbox.Emit(kit.Refused(v))
	}
}

// CloseView queues the close behind every show made before it.
func (h *stageHost) CloseView(plugin, id string) {
	if h.err != nil {
		return
	}
	h.inbox.Close(plugin, id, func() {
		if h.views != nil {
			h.views.closeView(plugin, id)
		}
	})
}

// PostToView queues data behind every view shown before it.
func (h *stageHost) PostToView(plugin, id, data string) {
	if h.err != nil {
		return
	}
	_ = h.post(func() {
		if h.views != nil {
			h.views.postTo(plugin, id, data)
		}
	})
}

// HTMLStatus is "" when plugins' own pages can be drawn here, else why not.
func (h *stageHost) HTMLStatus() string {
	switch {
	case h.err != nil:
		return h.err.Error()
	case h.web == nil:
		return errNoEngine.Error()
	}
	return h.web.Status()
}

func (h *stageHost) SetViewEvents(fn func(core.ViewEvent)) { h.inbox.SetEvents(fn) }
