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
	SetupWinKeysTalk  Key = "To talk with a key, use a tool of your choice to bind one to this command."
	SetupWinTalk      Key = "fazai ctl talk"

	SetupWinStartHint Key = "To start fazai when you sign in, press Windows+R, open this folder and put a shortcut to fazai.exe in it."
	SetupWinStartup   Key = "shell:startup"

	// PromptBusy answers a request, or the prompt's shortcut, while fazai works.
	PromptBusy Key = "fazai is still working. Type your request when it finishes."
	// PromptKept is a request that was sent just as fazai started something else.
	PromptKept Key = "fazai had already started something else. Your request is kept in the prompt."
	PromptFull Key = "The request is too long, so the end was left out."
)

// PromptShortcut says what the prompt's shortcut does.
func PromptShortcut(keys string) string {
	return keys + " opens the prompt to type a request, from any app."
}

// PromptShortcutTaken says that Windows gave the shortcut to another app.
func PromptShortcutTaken(keys string) string {
	return "Another app already uses " + keys + ". To type a request, choose Type a request in the tray menu."
}

// PromptShortcutFailed is any other reason not to have it.
func PromptShortcutFailed(keys string) string {
	return keys + " doesn't work on this computer. To type a request, choose Type a request in the tray menu."
}
