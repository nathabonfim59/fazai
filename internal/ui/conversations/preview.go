package conversations

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
)

const (
	// maxPreviews bounds how many of the newest conversations are read for their last reply.
	// Older rows say how many turns they had.
	maxPreviews = 50
	// previewRunes is more than a row shows; the row ellipsizes it.
	previewRunes = 160
)

// preview is a conversation's last reply as of updated.
type preview struct {
	updated time.Time
	text    string
}

// startPreviews reads the newest listed conversation whose preview is missing or older than the
// conversation, one at a time and never while a delete waits. A failed read counts as read, so
// it isn't tried again until the conversation changes.
func (m *Model) startPreviews() {
	if m.previews == nil || m.previewBusy || m.closed || m.pending != "" {
		return
	}
	for i, r := range m.rows {
		if i >= maxPreviews {
			return
		}
		if p, ok := m.previews[r.ID]; ok && p.updated.Equal(r.Updated) || r.ID == m.current {
			continue // the current one's row says that instead
		}
		m.previewBusy = true
		src, post, id, updated := m.src, m.post, r.ID, r.Updated
		m.spawn(func() {
			text := ""
			if c, err := src.LoadConversation(id); err == nil {
				text = previewOf(c.Messages)
			}
			post(func() { m.previewDone(id, preview{updated: updated, text: text}) })
		})
		return
	}
}

func (m *Model) previewDone(id string, p preview) {
	m.previewBusy = false
	if m.closed {
		return
	}
	defer m.flush()
	if m.indexOf(id) >= 0 {
		if m.previews[id].text != p.text {
			m.touch(partRows)
		}
		m.previews[id] = p
	}
	m.startPreviews()
}

// previewOf is the last reply on one line, cut to previewRunes.
func previewOf(msgs []core.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != core.RoleAssistant {
			continue
		}
		var b strings.Builder
		for w := range strings.FieldsSeq(msgs[i].Text) {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(w)
			if b.Len() >= previewRunes*utf8.UTFMax {
				break
			}
		}
		if s := []rune(b.String()); len(s) > previewRunes {
			return string(s[:previewRunes])
		}
		if b.Len() > 0 {
			return b.String()
		}
	}
	return ""
}
