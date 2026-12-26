package copybook

// Copy of the conversations window on Windows and macOS. The rest of its words are the
// Conversations page's.
const (
	ConversationsWindowTitle Key = "fazai conversations"
	// ConversationsOpen is the button in the settings window and the item in the tray menu.
	ConversationsOpen Key = "Conversations…"
	// ConversationsFull shows every step of a transcript in full, for the keyboard: a link in the
	// text does one step.
	ConversationsFull Key = "Show every step in full"
	// ConversationsTranscript names the text for assistive technology.
	ConversationsTranscript Key = "Transcript"
	// ConversationsTranscriptHint describes it there while it has steps to open.
	ConversationsTranscriptHint Key = "On a step that ends in Show more or Show less, Enter opens or closes it. Tab goes to a button for it."
	// ConversationsTranscriptHintMac is the same where a text to read has no caret.
	ConversationsTranscriptHintMac Key = "Left and Right go from one Show more or Show less to the next, and Return presses it. Tab goes to a button for it."
)

// ConversationsStepA11y names the button that opens or closes a step, k being what it shows.
func ConversationsStepA11y(k Key, step string) string { return Text(k) + ": " + step }
