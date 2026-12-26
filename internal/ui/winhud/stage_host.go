package winhud

import (
	"errors"
	"log/slog"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
)

// noPages is why a plugin's own page can't be shown. The rest of the sentence around it is the
// plugin system's.
const noPages = "Plugin pages can't be drawn on this system yet"

var errNoPages = errors.New(noPages)

// stageHost is core.Stage for the HUD. It exists before Run: what is asked for waits in the HUD's
// queue.
type stageHost struct {
	post  func(func()) error
	inbox *kit.Inbox
	err   error // why nothing can ever be drawn

	views *nativeStage // UI thread; nil before Run and once the HUD closes
}

var _ core.Stage = (*stageHost)(nil)

func newStageHost(post func(func()) error, err error) *stageHost {
	h := &stageHost{post: post, err: err}
	h.inbox = kit.NewInbox(func(fn func()) bool { return post(fn) == nil })
	return h
}

// ShowView queues v. A view that can't be drawn after all is logged and reported to its plugin
// as closed.
func (h *stageHost) ShowView(v core.View) error {
	switch {
	case h.err != nil:
		return h.err
	case v.HTML != "":
		return errNoPages
	case !h.inbox.Show(v, h.show):
		return errQueueClosed
	}
	return nil
}

func (h *stageHost) show(v core.View) {
	if h.views == nil {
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

// PostToView has no page to hand anything to.
func (h *stageHost) PostToView(string, string, string) {}

func (h *stageHost) HTMLStatus() string {
	if h.err != nil {
		return h.err.Error()
	}
	return noPages
}

func (h *stageHost) SetViewEvents(fn func(core.ViewEvent)) { h.inbox.SetEvents(fn) }
