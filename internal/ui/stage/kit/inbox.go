package kit

import (
	"sync"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Inbox takes what plugins ask of the views, on any goroutine, to the UI thread in the order it
// was asked. A view shown again before its last version was drawn replaces it in the queue, so a
// plugin that reports progress in a tight loop never builds a backlog.
type Inbox struct {
	post func(fn func()) bool

	mu      sync.Mutex
	waiting map[ID]*core.View
	events  func(core.ViewEvent)
}

// NewInbox makes an inbox. post queues a func for the UI thread, or reports false once that
// won't run any more.
func NewInbox(post func(fn func()) bool) *Inbox {
	return &Inbox{post: post, waiting: make(map[ID]*core.View)}
}

// Show has draw get the latest version of v on the UI thread. It reports false when that won't
// happen any more.
func (b *Inbox) Show(v core.View, draw func(core.View)) bool {
	v = Copy(v)
	k := IDOf(v)
	b.mu.Lock()
	defer b.mu.Unlock()
	if w := b.waiting[k]; w != nil {
		*w = v
		return true
	}
	w := &v
	b.waiting[k] = w
	if b.post(func() { draw(b.take(k, w)) }) {
		return true
	}
	delete(b.waiting, k)
	return false
}

func (b *Inbox) take(k ID, w *core.View) core.View {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting[k] == w {
		delete(b.waiting, k)
	}
	return *w
}

// Close has do run behind every Show made before it. A later Show is a new one, after it.
func (b *Inbox) Close(plugin, id string, do func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.waiting, ID{plugin, id})
	b.post(do)
}

// SetEvents sets the one receiver of what the user does.
func (b *Inbox) SetEvents(fn func(core.ViewEvent)) {
	b.mu.Lock()
	b.events = fn
	b.mu.Unlock()
}

// Emit tells the receiver, if there is one.
func (b *Inbox) Emit(ev core.ViewEvent) {
	b.mu.Lock()
	fn := b.events
	b.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
}

// Refused is the event for a view that can't be drawn after all.
func Refused(v core.View) core.ViewEvent {
	return core.ViewEvent{Plugin: v.Plugin, View: v.ID, Kind: core.ViewClosed, Columns: 1}
}
