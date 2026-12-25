package copybook

import "fmt"

// Settings page copy: the header and its actions, the agent and model group, the segmented
// choice labels and the save status. Controller errors and notices arrive already phrased
// and are shown literally; only the page's framing has keys here.
const (
	SettingsTitle   Key = "Settings"
	SettingsSave    Key = "Save"
	SettingsDiscard Key = "Discard changes"
	// SettingsApplied follows a successful Save. It says applied, not saved: the controller
	// takes the settings in memory at once and writes them to disk later, and a failed write
	// arrives as its own notice.
	SettingsApplied Key = "Applied"

	// Agent group: the agent the user picks, its saved setup check and the bounded model
	// picker. The row has its own name so the group heading is not repeated.
	SettingsGroupAgent Key = "Agent"
	SettingsAgent      Key = "Conversation agent"
	SettingsAgentHint  Key = "The agent that runs the conversation, using your own login."

	SettingsSetupPassed    Key = "Saved agent setup check passed."
	SettingsSetupUnchecked Key = "Saved agent setup check hasn't finished."
	SettingsSetupSavedOnly Key = "This draft isn't the saved agent, so its setup is unchecked."

	SettingsModelsUnchecked     Key = "Vision models haven't been requested."
	SettingsModelsLoading       Key = "Loading vision models…"
	SettingsModelsNone          Key = "No vision models returned."
	SettingsModelsNoMatches     Key = "No vision models match the search."
	SettingsModelHiddenBySearch Key = "The search hides the selected model. It stays selected."
	SettingsModelDefault        Key = "Default model"
	SettingsModelDefaultHint    Key = "Use the default model, marked below."
	SettingsModelAgentDefault   Key = "Default"
	SettingsModelSearch         Key = "Search models"
	SettingsModelSearchHint     Key = "Filter vision models by name or ID."
	SettingsModelsPrevious      Key = "Previous"
	SettingsModelsNext          Key = "Next"
	SettingsModelsPreviousHint  Key = "Show the previous page of models."
	SettingsModelsNextHint      Key = "Show the next page of models."
	SettingsModelsRetry         Key = "Retry"
	SettingsModelsRetryHint     Key = "Ask the agent for its vision models again."

	// Effort choice: supported by Claude Code and Codex.
	SettingsEffort        Key = "Effort"
	SettingsEffortHint    Key = "How long the agent thinks before acting."
	SettingsEffortDefault Key = "Default"
	SettingsEffortLow     Key = "Low"
	SettingsEffortMedium  Key = "Medium"
	SettingsEffortHigh    Key = "High"
	SettingsEffortXHigh   Key = "X-high"
	SettingsEffortMax     Key = "Max"

	// Approvals group: when fazai asks before acting, and whether it may act unwatched.
	SettingsGroupApprovals   Key = "Approvals"
	SettingsApprovals        Key = "Ask before"
	SettingsApprovalsHint    Key = "Shell commands always ask first, except in Yolo."
	SettingsApproveImportant Key = "Important steps"
	SettingsApproveEvery     Key = "Every change"
	SettingsApproveCommands  Key = "Commands only"
	SettingsApproveYolo      Key = "Yolo"
	SettingsYoloWarning      Key = "Yolo runs every action, even shell commands, without asking."
	SettingsTakeover         Key = "Require takeover detection"
	SettingsTakeoverHint     Key = "Act only while fazai can tell when you touch the mouse or keyboard."

	// Dictation group: what Hex is told and how long a conversation stays open.
	SettingsGroupDictation      Key = "Dictation"
	SettingsLanguage            Key = "Language hint"
	SettingsLanguageHint        Key = "Passed to Hex, like pt-BR. Leave empty to use Hex's setting."
	SettingsLanguagePlaceholder Key = "Hex's setting"
	SettingsFollowUp            Key = "Follow-up window"
	SettingsFollowUpHint        Key = "Requests within this time continue the same conversation, like 3m or 90s."

	// Voice group. The first hint is the promise about privacy, so it is always in sight.
	SettingsGroupVoice       Key = "Voice"
	SettingsSpeakSteps       Key = "Say what fazai is doing"
	SettingsSpeakStepsHint   Key = "Reads the capsule's steps aloud, with the names of buttons and windows. Text it types and commands are never read. All of it stays on this computer."
	SettingsSpeakReplies     Key = "Read the start of the answer"
	SettingsSpeakRepliesHint Key = "The first sentence only. The whole answer is on the screen."
	SettingsSpeakEngine      Key = "Voice engine"
	SettingsSpeakEngineHint  Key = "fazai never changes this by itself."
	SettingsSpeakLocal       Key = "Local model"
	SettingsSpeakSystem      Key = "System voice"
	SettingsSpeakSystemMeans Key = "System voice: the voices this computer already has, in English and Portuguese."
	SettingsSpeakNotChosen   Key = "Choose one. fazai stays silent until then."
	SettingsSpeakNone        Key = "Not chosen"
	SettingsSpeakLooking     Key = "Looking for voices…"
	SettingsSpeakUseSystem   Key = "Use the system voice"
	SettingsSpeakLookAgain   Key = "Look again"
	SettingsSpeakInstall     Key = "The system voice needs speech-dispatcher and a voice such as espeak-ng or RHVoice. Install them with your package manager, then look again."
	SettingsSpeakReady       Key = "On this computer. English only: answers in Portuguese aren't read."
	SettingsSpeakRemoving    Key = "Removing the model…"
	SettingsSpeakCancelling  Key = "Cancelling…"
	SettingsSpeakDownload    Key = "Download"
	SettingsSpeakCancel      Key = "Cancel"
	SettingsSpeakRemove      Key = "Remove the model"
	SettingsSpeakProgress    Key = "Download progress"
	SettingsVoiceEnglish     Key = "English voice"
	SettingsVoiceEnglishHint Key = "Reads the steps, and answers in English."
	SettingsVoicePortuguese  Key = "Portuguese voice"
	SettingsVoicePortHint    Key = "Reads answers in Portuguese."
	SettingsVoiceDefault     Key = "Default voice"
	SettingsVoiceNoEnglish   Key = "No English voice was found, so the steps aren't read. espeak-ng and RHVoice have English voices."
	SettingsVoiceNoPort      Key = "No Portuguese voice was found, so answers in Portuguese aren't read. espeak-ng and RHVoice have Portuguese voices."
	SettingsVoiceGone        Key = "The chosen voice isn't on this computer any more. Choose another."
	SettingsVoiceTest        Key = "Test"
	SettingsVoiceStop        Key = "Stop"
	SettingsSpeed            Key = "Speed"
	SettingsSpeedHint        Key = "How fast it reads."
	SettingsSpeedSlow        Key = "Slow"
	SettingsSpeedNormal      Key = "Normal"
	SettingsSpeedFast        Key = "Fast"
	SettingsSpeedFaster      Key = "Faster"
	SettingsVolume           Key = "Volume"
	SettingsVolumeHint       Key = "Beside the system's own volume."
	SettingsVolume40         Key = "40%"
	SettingsVolume60         Key = "60%"
	SettingsVolume80         Key = "80%"
	SettingsVolume100        Key = "100%"

	// What a test says, in the language it tests.
	SettingsTestEnglish    Key = "This is how fazai reads its steps to you."
	SettingsTestPortuguese Key = "É assim que o fazai lê as respostas para você."

	// The Windows and macOS windows have no download button and no voice list.
	SettingsSpeakNativeHint Key = "Local model: English only, downloaded with “fazai voice download”. System voice (suggested): the voices this computer already has. fazai never changes this by itself."

	// Screen group.
	SettingsGroupScreen Key = "Screen"
	SettingsOverlay     Key = "Show markers and annotations"
	SettingsHTML        Key = "Custom HTML screens"
	SettingsHTMLHint    Key = "Plugins and the agent can show pages they made themselves. The pages have no network."
	SettingsOverlayHint Key = "Mark where fazai is about to click or type, and draw the circles, arrows and labels it adds."
	SettingsHUDEdge     Key = "HUD position"
	SettingsHUDEdgeHint Key = "The edge of the screen the HUD appears on."
	SettingsEdgeTop     Key = "Top"
	SettingsEdgeBottom  Key = "Bottom"
	SettingsTheme       Key = "Theme"
	SettingsThemeHint   Key = "How this window looks. The HUD is always dark."
	SettingsThemeSystem Key = "System"
	SettingsThemeLight  Key = "Light"
	SettingsThemeDark   Key = "Dark"

	// The Setup entry: Hex, startup and key bindings live on the Setup page.
	SettingsSetupLink     Key = "Hex, start at login and shortcuts"
	SettingsSetupLinkHint Key = "Check them on the Setup page."

	// SettingsDismiss closes the notice strip; the notice text itself is the backend's.
	SettingsDismiss Key = "Dismiss"

	// SettingsSelectedMark marks the chosen segment of a choice. It is decorative: the
	// button's pressed state carries the choice for assistive technology.
	SettingsSelectedMark Key = "✓"

	// The native Windows window names itself and its model list, which GTK gets from the
	// app window and from the rows.
	SettingsWindowTitle Key = "fazai settings"
	SettingsModelList   Key = "Vision models"

	// settingsSaveFailed leads a controller error, which follows as its own sentence.
	settingsSaveFailed = "Couldn't save your settings."
)

// SettingsSaveFailed says the controller refused a save; reason is its error text, shown
// literally after our sentence.
func SettingsSaveFailed(reason string) string {
	if reason == "" {
		return settingsSaveFailed
	}
	return settingsSaveFailed + " " + reason
}

// SettingsModelsFailed says the agent's model list could not be read; reason is the
// backend's literal error after the plain prefix.
func SettingsModelsFailed(reason string) string {
	return "Model list: " + reason
}

// SettingsModelsCount counts returned vision models with a singular form for one.
func SettingsModelsCount(n int) string {
	if n == 1 {
		return "1 vision model returned"
	}
	return fmt.Sprintf("%d vision models returned", n)
}

// SettingsModelsPage is the picker's one-based page position.
func SettingsModelsPage(page, pages int) string {
	return fmt.Sprintf("Page %d of %d", page, pages)
}

// SettingsModelUnavailable explains that a saved or draft model is absent from the agent's
// returned vision models. It stays selectable nowhere else, but remains the draft until the
// user chooses another model.
func SettingsModelUnavailable(id string) string {
	return fmt.Sprintf("The selected model isn't in the returned vision models: %s. It stays selected until you choose another.", id)
}

// SettingsModelLabel is a model row's accessible name: its display name plus the exact ID,
// so models with the same name stay distinct. The CLI-default row has no ID.
func SettingsModelLabel(name, id string) string {
	if id == "" {
		return name
	}
	return name + ", " + id
}

// SettingsModelDefaultMeta marks the model used when none is selected.
func SettingsModelDefaultMeta(id string) string {
	return Text(SettingsModelAgentDefault) + " · " + id
}

// SettingsAbout is the accessible description of a control: its row title and the row's
// description, read after the control's own label.
func SettingsAbout(title, hint Key) string {
	return Text(title) + ". " + Text(hint)
}

// SettingsHTMLMissing says what keeps custom HTML screens from working here.
func SettingsHTMLMissing(why string) string { return why + "." }

// megabytes is a download's size as people read it.
func megabytes(bytes int64) int64 { return (bytes + 500_000) / 1_000_000 }

// SettingsSpeakLocalMeans says what choosing the local model brings, before it is chosen. It is
// the suggested engine on Linux, where most computers have no voice of their own.
func SettingsSpeakLocalMeans(size int64, source string) string {
	return fmt.Sprintf("Local model (suggested): English only, %d MB, downloaded once from %s.", megabytes(size), source)
}

// SettingsSpeakOffer is what the user agrees to with Download.
func SettingsSpeakOffer(size int64, source, licence string) string {
	return fmt.Sprintf("%d MB from %s. English only. %s licence.", megabytes(size), source, licence)
}

// SettingsSpeakReadyWith adds the licence to a model that is on this computer.
func SettingsSpeakReadyWith(licence string) string {
	return Text(SettingsSpeakReady) + " " + licence + " licence."
}

// SettingsSpeakDone is how far a download is.
func SettingsSpeakDone(done, total int64) string {
	return fmt.Sprintf("%d of %d MB", megabytes(done), megabytes(total))
}

// SettingsSpeakProblem says why the chosen engine is silent; why is the engine's own text.
func SettingsSpeakProblem(why string) string { return "It can't speak: " + why + "." }

// SettingsSpeakModelFailed says why a download or a removal didn't work.
func SettingsSpeakModelFailed(why string) string { return "That didn't work: " + why + "." }

// SettingsVoiceTestFailed says why a test wasn't heard.
func SettingsVoiceTestFailed(why string) string { return "The test didn't work: " + why + "." }

// SettingsVoicesHidden counts the voices left out of the lists.
func SettingsVoicesHidden(n int) string {
	if n == 1 {
		return "1 voice isn't listed because fazai can't tell that it works offline."
	}
	return fmt.Sprintf("%d voices aren't listed because fazai can't tell that they work offline.", n)
}
