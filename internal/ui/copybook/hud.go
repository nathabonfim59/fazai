package copybook

import (
	"fmt"
	"strings"
)

// HUD copy: status labels, notices, the entry prompt, action names and accessible names.
// Anything the backend already phrases (step titles, approval title/detail/risk, notice and
// error text, pause reasons) is shown literally and has no key here; only a fallback is kept
// for text that can be empty.
const (
	// Status labels, one per core.State. Ongoing states end in "…".
	HUDListening    Key = "Listening…"
	HUDTranscribing Key = "Transcribing…"
	HUDThinking     Key = "Thinking…"
	HUDActing       Key = "Working…"
	HUDWaiting      Key = "Approval needed"
	HUDPaused       Key = "Paused"
	HUDDone         Key = "Done"
	HUDError        Key = "Something went wrong"

	// HUDPauseFallback is the paused reason when EvState carries no text.
	HUDPauseFallback Key = "You took over the mouse or keyboard"
	// HUDTakeoverOff warns that physical-input watching is off and takeover cannot pause a turn.
	HUDTakeoverOff Key = "Takeover detection is off"
	// HUDEntryPrompt is the placeholder in the text entry.
	HUDEntryPrompt Key = "Type a request…"
	HUDYolo        Key = "Yolo mode"

	// HUDEntryTitle heads the text entry, and the keys below say what they do in it.
	HUDEntryTitle    Key = "What should I do?"
	HUDEntrySendKey  Key = "Enter"
	HUDEntrySend     Key = "sends it"
	HUDEntryCloseKey Key = "Esc"
	HUDEntryClose    Key = "closes"

	// Action names on buttons. HUDClose doubles as the close button's accessible name.
	HUDAllow    Key = "Allow"
	HUDDeny     Key = "Deny"
	HUDResume   Key = "Resume"
	HUDStop     Key = "Stop"
	HUDClose    Key = "Close"
	HUDExpand   Key = "Expand"
	HUDCollapse Key = "Collapse"
	// HUDPrevious and HUDNext turn the pages of a long decision.
	HUDPrevious Key = "Previous"
	HUDNext     Key = "Next"
	// HUDAllowUnread stands in for HUDAllow until all of a long decision was on screen.
	HUDAllowUnread Key = "Scroll to the end"

	// Accessible names for the capsule, the entry and the icon-only expand control.
	HUDA11yCapsule       Key = "fazai status"
	HUDA11yEntry         Key = "Type a request"
	HUDA11yExpandReply   Key = "Expand reply"
	HUDA11yCollapseReply Key = "Collapse reply"
)

// agentNote says whose words these are: the agent's are never fazai's.
const agentNote = "The agent says: “%s”"

// AgentNote returns the agent's explanation of a step as the capsule shows it, or "" for none.
func AgentNote(note string) string {
	if note == "" {
		return ""
	}
	// Its own quotation marks can't end ours.
	return fmt.Sprintf(agentNote, strings.NewReplacer("“", `"`, "”", `"`).Replace(note))
}

// pageOrdinal is private to this file: PageN is the boundary a locale reimplements.
const pageOrdinal = "Page %d"

// PageN returns the label of a page of a long decision, e.g. "Page 2".
func PageN(n int) string {
	return fmt.Sprintf(pageOrdinal, n)
}
