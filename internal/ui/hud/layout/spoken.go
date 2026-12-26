package layout

import (
	"strings"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// Spoken is what a screen reader reads for the whole capsule, one item a line. A question comes
// whole, however many pages it takes on screen, with its hidden characters shown as there. A reply
// is read once it is finished, and not beside a question, which has to be heard.
func Spoken(s Scene) string {
	if s.Shape == Hidden {
		return ""
	}
	var lines []string
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			lines = append(lines, text)
		}
	}
	add(copybook.Text(copybook.HUDA11yCapsule))
	add(Title(s))
	add(s.Stable + " " + s.Tentative)
	add(s.Count)
	if s.Yolo {
		add(copybook.Text(copybook.HUDYolo))
	}
	if s.HasApproval {
		visible := VisibleCommand
		if s.Approval.Prose {
			visible = VisibleProse
		}
		add(VisibleProse(s.Approval.Title))
		add(VisibleProse(s.Approval.Risk))
		add(VisibleProse(s.Approval.How))
		add(VisibleProse(s.Approval.Note))
		add(visible(s.Approval.Detail))
	}
	if s.Paused {
		add(s.Reason)
	}
	add(s.Notice)
	add(s.Error)
	if s.ReplyFinal && !s.HasApproval {
		add(s.Reply)
	}
	return strings.Join(lines, "\n")
}
