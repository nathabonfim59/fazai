package copybook

// Windows copy: the prompt and the Setup window. (The file isn't windows.go, which Go would build
// on Windows only.)
const (
	// SetupCheckWinA11y is SetupCheckA11y on Windows, by the name Windows gives it.
	SetupCheckWinA11y Key = "UI Automation"

	SetupWindowTitle Key = "fazai setup"
	// SetupOpen is the button in the settings window.
	SetupOpen Key = "Setup…"

	SetupWinGuide    Key = "How to set up fazai on Windows"
	SetupWinGuideURL Key = "https://nathabonfim59.github.io/fazai/windows#set-up"

	SetupWinKeysTitle Key = "Keyboard shortcuts"
	// SetupWinKeysNone is when the user removed them all.
	SetupWinKeysNone Key = "There are none. You can choose them in the settings."

	SetupWinStartHint Key = "To start fazai when you sign in, press Windows+R, open this folder and put a shortcut to fazai.exe in it."
	SetupWinStartup   Key = "shell:startup"

	// The Prompt notices have one line in the capsule, so they are short.

	// PromptBusy answers a request, or the prompt's shortcut, while fazai works.
	PromptBusy Key = "fazai is still working. Type your request when it finishes."
	// TalkBusy is the same for the shortcut to talk.
	TalkBusy Key = "fazai is still working. Talk when it finishes."
	// PromptKept is a request that was sent just as fazai started something else.
	PromptKept Key = "fazai was busy, so nothing was sent. Your text is in the prompt."
	PromptFull Key = "The request is too long, so the end was left out."
)

// PromptShortcut says what the prompt's shortcut does.
func PromptShortcut(keys string) string {
	return keys + " opens the prompt to type a request, from any app."
}

// TalkShortcut says what the shortcut to talk does.
func TalkShortcut(keys string) string {
	return keys + " starts listening and, pressed again, sends. You can also hold it while you talk."
}
