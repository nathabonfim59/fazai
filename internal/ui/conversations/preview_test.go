package conversations

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

func previewsHarness(t *testing.T, current string) *harness {
	t.Helper()
	h := newHarness(t, current)
	h.m.previews = map[string]preview{} // as Options.Previews does
	return h
}

func (h *harness) preview(id string) string {
	h.t.Helper()
	for _, r := range h.m.View().Rows {
		if r.ID == id {
			return r.Preview
		}
	}
	h.t.Fatalf("no row %s", id)
	return ""
}

func TestRowsShowHowEachConversationEnded(t *testing.T) {
	h := previewsHarness(t, "a")
	h.loaded()
	if got := h.preview("b"); got != "Done: b" {
		t.Errorf("preview = %q, want the last reply", got)
	}
	if got := h.preview("a"); got != "" {
		t.Errorf("the current conversation has the preview %q; its row says it is current", got)
	}
}

func TestPreviewsAreReadOncePerChange(t *testing.T) {
	h := previewsHarness(t, "a")
	h.loaded()
	before := h.src.count("load:c")
	h.loaded()
	if got := h.src.count("load:c"); got != before {
		t.Errorf("an unchanged conversation was read again for its preview: %d reads, then %d", before, got)
	}
	h.src.mu.Lock()
	h.src.list[2].Updated = base
	c := conv("c", "Oldest")
	c.Messages = append(c.Messages, core.Message{Role: core.RoleAssistant, Text: "Changed", At: base})
	h.src.convs["c"] = c
	h.src.mu.Unlock()
	h.loaded()
	if got := h.preview("c"); got != "Changed" {
		t.Errorf("preview after a change = %q", got)
	}
}

func TestPreviewsReadOneConversationAtATime(t *testing.T) {
	h := previewsHarness(t, "")
	h.m.Refresh()
	for range 20 {
		loads := 0
		h.src.mu.Lock()
		h.src.calls = nil
		h.src.mu.Unlock()
		h.runWorkers()
		h.src.mu.Lock()
		for _, c := range h.src.calls {
			if strings.HasPrefix(c, "load:") {
				loads++
			}
		}
		h.src.mu.Unlock()
		if loads > 2 { // one for the transcript, one for a preview
			t.Fatalf("%d conversations read at once", loads)
		}
		h.deliver()
	}
}

func TestFailedPreviewIsNotRetried(t *testing.T) {
	h := previewsHarness(t, "a")
	delete(h.src.convs, "b")
	h.loaded()
	if got := h.preview("b"); got != "" {
		t.Errorf("preview of an unreadable conversation = %q", got)
	}
	before := h.src.count("load:b")
	h.loaded()
	if got := h.src.count("load:b"); got != before {
		t.Errorf("an unreadable conversation was read again: %d, then %d", before, got)
	}
}

func TestNoPreviewIsReadWhileADeleteWaits(t *testing.T) {
	h := previewsHarness(t, "a")
	h.loaded()
	h.src.mu.Lock()
	h.src.delErr = errors.New("busy")
	h.src.mu.Unlock()
	h.m.Select("b")
	h.settle()
	h.m.RequestDelete("b")
	h.m.ConfirmDelete("b")
	h.m.previews = map[string]preview{}
	h.workers = nil // the delete is out and hasn't answered
	h.m.startPreviews()
	if len(h.workers) != 0 {
		t.Error("a preview was read while a delete was out")
	}
}

func TestWithoutPreviewsNothingMoreIsRead(t *testing.T) {
	h := newHarness(t, "a")
	h.loaded()
	if h.src.has("load:b") || h.src.has("load:c") {
		t.Errorf("conversations were read that nobody selected: %v", h.src.calls)
	}
}

func TestPreviewOf(t *testing.T) {
	say := func(role core.Role, text string) core.Message {
		return core.Message{Role: role, Text: text, At: time.Time{}}
	}
	for _, c := range []struct {
		name string
		msgs []core.Message
		want string
	}{
		{"none", nil, ""},
		{"no reply", []core.Message{say(core.RoleUser, "Open it")}, ""},
		{"last reply on one line", []core.Message{say(core.RoleAssistant, "First"), say(core.RoleAssistant, "Two\n\n  lines\there"), say(core.RoleUser, "ok")}, "Two lines here"},
		{"a blank reply is skipped", []core.Message{say(core.RoleAssistant, "Kept"), say(core.RoleAssistant, " \n")}, "Kept"},
		{"long", []core.Message{say(core.RoleAssistant, strings.Repeat("é", 5000))}, strings.Repeat("é", previewRunes)},
	} {
		if got := previewOf(c.msgs); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
