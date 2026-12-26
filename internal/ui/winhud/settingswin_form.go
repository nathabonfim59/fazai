package winhud

import (
	"slices"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
)

// The Windows settings window's controls without Windows: what they are, what the model's view
// makes them show and what using one does. The rules themselves are settings.Model's, shared
// with the GTK page.

// ctlID names a control. IDOK and IDCANCEL (1 and 2) stay free.
type ctlID int

const (
	ctlTitle ctlID = iota + 100
	ctlApplied
	ctlDiscard
	ctlSave
	ctlFailure
	ctlNotice
	ctlDismiss

	// Everything from here scrolls.
	ctlAgentHeading
	ctlAgentLabel
	ctlAgentHint
	ctlAgent0
	ctlAgent1
	ctlAgent2
	ctlSetupStatus
	ctlCatalogStatus
	ctlRetry
	ctlModelNote
	ctlSearchLabel
	ctlSearch
	ctlNoMatches
	ctlModelsLabel
	ctlModels
	ctlEffortLabel
	ctlEffortHint
	ctlEffort0
	ctlEffort1
	ctlEffort2
	ctlEffort3
	ctlEffort4
	ctlEffort5
	ctlApprovalsHeading
	ctlApprovalsLabel
	ctlApprovalsHint
	ctlApprove0
	ctlApprove1
	ctlApprove2
	ctlApprove3
	ctlYoloWarning
	ctlTakeover
	ctlTakeoverHint
	ctlDictationHeading
	ctlLanguageLabel
	ctlLanguageHint
	ctlLanguage
	ctlFollowUpLabel
	ctlFollowUpHint
	ctlFollowUp
	ctlKeysHeading
	ctlTalkLine // each shortcut's controls are in one run: see settings_keys.go
	ctlTalkHint
	ctlTalkChange
	ctlTalkDefault
	ctlTalkRemove
	ctlTalkNote
	ctlTypeLine
	ctlTypeHint
	ctlTypeChange
	ctlTypeDefault
	ctlTypeRemove
	ctlTypeNote
	ctlVoiceHeading
	ctlSpeakSteps
	ctlSpeakStepsHint
	ctlSpeakReplies
	ctlSpeakRepliesHint
	ctlSpeakEngineLabel
	ctlSpeakLocalHint
	ctlSpeakEngineHint
	ctlSpeakEngine0
	ctlSpeakEngine1
	ctlSpeakEngine2
	ctlSpeakNotChosen
	ctlSpeakProblem // from here to ctlVoicesHidden: see settings_voice.go
	ctlSpeakAgain
	ctlSpeakUseSystem
	ctlSpeakModelText
	ctlSpeakModelErr
	ctlSpeakDownload
	ctlSpeakCancel
	ctlSpeakTest
	ctlSpeakRemove
	ctlVoiceENLabel
	ctlVoiceENHint
	ctlVoiceEN
	ctlVoiceENNote
	ctlVoiceENErr
	ctlVoiceENTest
	ctlVoicePTLabel
	ctlVoicePTHint
	ctlVoicePT
	ctlVoicePTNote
	ctlVoicePTErr
	ctlVoicePTTest
	ctlVoicesHidden
	ctlSpeedLabel
	ctlSpeed0
	ctlSpeed1
	ctlSpeed2
	ctlSpeed3
	ctlVolumeLabel
	ctlVolume0
	ctlVolume1
	ctlVolume2
	ctlVolume3
	ctlScreenHeading
	ctlOverlay
	ctlOverlayHint
	ctlEdgeLabel
	ctlEdgeHint
	ctlEdge0
	ctlEdge1
	ctlThemeLabel
	ctlThemeHint
	ctlTheme0
	ctlTheme1
	ctlTheme2
	ctlHTML
	ctlHTMLHint
	ctlHTMLMissing // why pages can't be shown here
	ctlStartHeading
	ctlStart
	ctlStartHint
	ctlStartNote
	ctlHexStatus
	ctlPlugins // opens the plugins window; after ctlConvs
	ctlConvs   // the same for the conversations; first in the body
	ctlSetup   // opens the Setup window
)

// ctlKind is the native control a spec becomes.
type ctlKind uint8

const (
	kindText    ctlKind = iota // wrapped static text
	kindHeading                // a group's title
	kindButton
	kindRadio
	kindCheck
	kindEdit
	kindList
	kindMessage // read-only multiline edit: long backend text scrolls instead of clipping
)

type ctlSpec struct {
	id   ctlID
	kind ctlKind
	text string // fixed text, with its "&" mnemonic; "" for what the view fills in
}

// header reports a control above the scrolled body.
func (id ctlID) header() bool { return id < ctlAgentHeading }

// choiceGroup is one radio group: its first control and options, in order.
type choiceGroup struct {
	first   ctlID
	options []settings.Option
	value   func(settings.View) string
	pick    func(*settings.Model, string)
}

// speakEngineOptions has a choice for "nothing chosen": Windows checks the first radio of a group
// without a checked one as soon as Tab reaches it, and no engine may be chosen that way.
func speakEngineOptions() []settings.Option {
	return append([]settings.Option{{Label: copybook.SettingsSpeakNone}}, settings.SpeakEngineOptions()...)
}

func choiceGroups() []choiceGroup {
	return []choiceGroup{
		{ctlAgent0, settings.AgentOptions(),
			func(v settings.View) string { return string(v.Form.Agent) },
			func(m *settings.Model, s string) { m.SetAgent(core.AgentKind(s)) }},
		{ctlEffort0, settings.EffortOptions(),
			func(v settings.View) string { return string(v.Form.Effort) },
			func(m *settings.Model, s string) { m.Edit(func(f *settings.Form) { f.Effort = core.Effort(s) }) }},
		{ctlApprove0, settings.ApprovalOptions(),
			func(v settings.View) string { return string(v.Form.Approvals) },
			func(m *settings.Model, s string) {
				m.Edit(func(f *settings.Form) { f.Approvals = core.ApprovalMode(s) })
			}},
		{ctlSpeakEngine0, speakEngineOptions(),
			func(v settings.View) string { return string(v.Form.SpeakEngine) },
			func(m *settings.Model, s string) {
				m.Edit(func(f *settings.Form) { f.SetSpeakEngine(core.SpeakEngine(s)) })
			}},
		{ctlSpeed0, settings.SpeedOptions(),
			func(v settings.View) string { return v.Form.Speed() },
			func(m *settings.Model, s string) { m.Edit(func(f *settings.Form) { f.SetSpeed(s) }) }},
		{ctlVolume0, settings.VolumeOptions(),
			func(v settings.View) string { return v.Form.Volume() },
			func(m *settings.Model, s string) { m.Edit(func(f *settings.Form) { f.SetVolume(s) }) }},
		{ctlEdge0, settings.EdgeOptions(),
			func(v settings.View) string { return string(v.Form.HUDEdge) },
			func(m *settings.Model, s string) { m.Edit(func(f *settings.Form) { f.HUDEdge = core.HUDEdge(s) }) }},
		{ctlTheme0, settings.ThemeOptions(),
			func(v settings.View) string { return string(v.Form.Theme) },
			func(m *settings.Model, s string) { m.Edit(func(f *settings.Form) { f.Theme = core.Theme(s) }) }},
	}
}

// mnemonic marks the first occurrence of key in text as its Alt shortcut.
func mnemonic(text string, key byte) string {
	for i := 0; i < len(text); i++ {
		if text[i] == key {
			return text[:i] + "&" + text[i:]
		}
	}
	return text
}

// settingsControls lists the controls as they read, top to bottom. creationOrder is the order
// they are made in.
func settingsControls() []ctlSpec {
	text := copybook.Text
	specs := []ctlSpec{
		{ctlTitle, kindHeading, text(copybook.SettingsTitle)},
		{ctlApplied, kindText, text(copybook.SettingsApplied)},
		{ctlDiscard, kindButton, mnemonic(text(copybook.SettingsDiscard), 'D')},
		{ctlSave, kindButton, mnemonic(text(copybook.SettingsSave), 'S')},
		{ctlFailure, kindMessage, ""},
		{ctlNotice, kindMessage, ""},
		{ctlDismiss, kindButton, mnemonic(text(copybook.SettingsDismiss), 'i')},
	}
	add := func(id ctlID, k ctlKind, s string) { specs = append(specs, ctlSpec{id, k, s}) }
	radios := func(first ctlID) {
		for _, g := range choiceGroups() {
			if g.first == first {
				for i, o := range g.options {
					add(first+ctlID(i), kindRadio, text(o.Label))
				}
			}
		}
	}

	add(ctlConvs, kindButton, text(copybook.ConversationsOpen))
	add(ctlPlugins, kindButton, mnemonic(text(copybook.PluginsOpen), 'g'))
	add(ctlSetup, kindButton, text(copybook.SetupOpen))
	add(ctlAgentHeading, kindHeading, text(copybook.SettingsGroupAgent))
	add(ctlAgentLabel, kindText, mnemonic(text(copybook.SettingsAgent), 'C'))
	add(ctlAgentHint, kindText, text(copybook.SettingsAgentHint))
	radios(ctlAgent0)
	add(ctlSetupStatus, kindText, "")
	add(ctlCatalogStatus, kindText, "")
	add(ctlRetry, kindButton, mnemonic(text(copybook.SettingsModelsRetry), 'R'))
	add(ctlModelNote, kindText, "")
	add(ctlSearchLabel, kindText, mnemonic(text(copybook.SettingsModelSearch), 'm'))
	add(ctlSearch, kindEdit, "")
	add(ctlNoMatches, kindText, text(copybook.SettingsModelsNoMatches))
	add(ctlModelsLabel, kindText, mnemonic(text(copybook.SettingsModelList), 'V'))
	add(ctlModels, kindList, "")
	add(ctlEffortLabel, kindText, mnemonic(text(copybook.SettingsEffort), 'E'))
	add(ctlEffortHint, kindText, text(copybook.SettingsEffortHint))
	radios(ctlEffort0)

	add(ctlApprovalsHeading, kindHeading, text(copybook.SettingsGroupApprovals))
	add(ctlApprovalsLabel, kindText, mnemonic(text(copybook.SettingsApprovals), 'A'))
	add(ctlApprovalsHint, kindText, text(copybook.SettingsApprovalsHint))
	radios(ctlApprove0)
	add(ctlYoloWarning, kindText, text(copybook.SettingsYoloWarning))
	add(ctlTakeover, kindCheck, mnemonic(text(copybook.SettingsTakeover), 't'))
	add(ctlTakeoverHint, kindText, text(copybook.SettingsTakeoverHint))

	add(ctlDictationHeading, kindHeading, text(copybook.SettingsGroupDictation))
	add(ctlLanguageLabel, kindText, mnemonic(text(copybook.SettingsLanguage), 'L'))
	add(ctlLanguageHint, kindText, text(copybook.SettingsLanguageHint))
	add(ctlLanguage, kindEdit, "")
	add(ctlFollowUpLabel, kindText, mnemonic(text(copybook.SettingsFollowUp), 'F'))
	add(ctlFollowUpHint, kindText, text(copybook.SettingsFollowUpHint))
	add(ctlFollowUp, kindEdit, "")

	addKeyControls(add)

	add(ctlVoiceHeading, kindHeading, text(copybook.SettingsGroupVoice))
	add(ctlSpeakSteps, kindCheck, mnemonic(text(copybook.SettingsSpeakSteps), 'w'))
	add(ctlSpeakStepsHint, kindText, text(copybook.SettingsSpeakStepsHint))
	add(ctlSpeakReplies, kindCheck, mnemonic(text(copybook.SettingsSpeakReplies), 'h'))
	add(ctlSpeakRepliesHint, kindText, text(copybook.SettingsSpeakRepliesHint))
	add(ctlSpeakEngineLabel, kindText, mnemonic(text(copybook.SettingsSpeakEngine), 'n'))
	add(ctlSpeakLocalHint, kindText, "")
	add(ctlSpeakEngineHint, kindText, text(copybook.SettingsSpeakNativeHint))
	radios(ctlSpeakEngine0)
	addVoiceControls(add)
	add(ctlSpeedLabel, kindText, text(copybook.SettingsSpeed))
	radios(ctlSpeed0)
	add(ctlVolumeLabel, kindText, mnemonic(text(copybook.SettingsVolume), 'u'))
	radios(ctlVolume0)

	add(ctlScreenHeading, kindHeading, text(copybook.SettingsGroupScreen))
	add(ctlOverlay, kindCheck, mnemonic(text(copybook.SettingsOverlay), 'k'))
	add(ctlOverlayHint, kindText, text(copybook.SettingsOverlayHint))
	add(ctlEdgeLabel, kindText, mnemonic(text(copybook.SettingsHUDEdge), 'p'))
	add(ctlEdgeHint, kindText, text(copybook.SettingsHUDEdgeHint))
	radios(ctlEdge0)
	add(ctlThemeLabel, kindText, text(copybook.SettingsTheme))
	add(ctlThemeHint, kindText, text(copybook.SettingsThemeHint))
	radios(ctlTheme0)
	add(ctlHTML, kindCheck, text(copybook.SettingsHTML))
	add(ctlHTMLHint, kindText, text(copybook.SettingsHTMLHint))
	add(ctlHTMLMissing, kindText, "")
	addStartupControls(add)
	add(ctlHexStatus, kindText, "")
	return specs
}

// creationOrder is the order the windows are made in, which is the tab order and what names an
// unlabelled edit or list: the text before it. So the hinted fields make their hint ahead of
// their label.
func creationOrder(specs []ctlSpec) []ctlSpec {
	out := slices.Clone(specs)
	for i := 2; i < len(out); i++ {
		switch out[i].id {
		case ctlLanguage, ctlFollowUp, ctlVoiceEN, ctlVoicePT:
			out[i-2], out[i-1] = out[i-1], out[i-2]
		}
	}
	return out
}

// mutedText reports the texts that explain the control beside them.
func mutedText(id ctlID) bool {
	switch id {
	case ctlApplied, ctlAgentHint, ctlEffortHint, ctlApprovalsHint, ctlTakeoverHint, ctlLanguageHint, ctlFollowUpHint,
		ctlSpeakStepsHint, ctlSpeakRepliesHint, ctlSpeakLocalHint, ctlSpeakEngineHint, ctlVoiceENHint, ctlVoicePTHint, ctlVoicesHidden, ctlOverlayHint, ctlEdgeHint, ctlThemeHint, ctlHTMLHint, ctlTalkHint, ctlTypeHint, ctlStartHint:
		return true
	}
	return false
}

// plainLabel is a label without its Alt mnemonic, which macOS does not have. A mnemonic's "&" is
// right before its letter; one between spaces is text.
func plainLabel(s string) string {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '&' && s[i+1] != ' ' {
			return s[:i] + s[i+1:]
		}
	}
	return s
}

// fieldNames is what the fields and lists are called, for assistive technology: they show no name of
// their own.
func fieldNames(specs []ctlSpec) map[ctlID]string {
	m, before := map[ctlID]string{}, ""
	for _, s := range specs {
		switch s.kind {
		case kindEdit, kindList:
			m[s.id] = before
		case kindText:
			if !mutedText(s.id) {
				before = plainLabel(s.text)
			}
		}
	}
	return m
}

// ctlState is what the view decides about one control. text applies only when setText is set,
// so fixed labels are left alone.
type ctlState struct {
	text                               string
	setText, hidden, disabled, checked bool
}

// modelList is the list's rows: the default entry, then the matches. selected is -1 when the
// draft model is not among the rows (hidden by the search, or no longer listed).
type modelList struct {
	rows     []string
	ids      []string
	selected int
}

func (l modelList) sameRows(o modelList) bool {
	return slices.Equal(l.rows, o.rows) && slices.Equal(l.ids, o.ids)
}

func modelsOf(v settings.View) modelList {
	l := modelList{
		rows:     []string{copybook.Text(copybook.SettingsModelDefault)},
		ids:      []string{""},
		selected: -1,
	}
	for _, m := range v.Catalog.Matches {
		title, meta, _ := settings.ModelRow(m)
		l.rows = append(l.rows, title+" — "+meta)
		l.ids = append(l.ids, m.ID)
	}
	if v.Ready {
		l.selected = slices.Index(l.ids, v.Catalog.Selected)
	}
	return l
}

// settingsStates maps the view to every control whose appearance depends on it.
func settingsStates(v settings.View) map[ctlID]ctlState {
	m := map[ctlID]ctlState{}
	message := func(id ctlID, s string) { m[id] = ctlState{text: s, setText: true, hidden: s == ""} }
	message(ctlFailure, v.Failed)
	message(ctlNotice, v.Notice)
	message(ctlSetupStatus, v.SetupStatus)
	message(ctlCatalogStatus, v.CatalogStatus)
	message(ctlModelNote, v.Note)
	message(ctlHexStatus, v.Hex)
	m[ctlDismiss] = ctlState{hidden: v.Notice == ""}
	m[ctlApplied] = ctlState{hidden: !v.Saved}
	m[ctlSave] = ctlState{disabled: !v.Dirty}
	m[ctlDiscard] = ctlState{disabled: !v.Dirty}
	m[ctlRetry] = ctlState{hidden: !v.RetryShown}
	m[ctlPlugins] = ctlState{hidden: true} // the window knows whether there are any
	m[ctlConvs] = ctlState{hidden: true}   // and whether it can show them
	m[ctlSetup] = ctlState{hidden: true}   // and whether Setup is a window of its own
	m[ctlNoMatches] = ctlState{hidden: !v.NoMatches}
	m[ctlYoloWarning] = ctlState{hidden: !v.YoloWarning}

	effortHidden := v.Ready && !v.EffortVisible
	m[ctlEffortLabel] = ctlState{hidden: effortHidden}
	m[ctlEffortHint] = ctlState{hidden: effortHidden}
	// Until something is read aloud, how it is read is left out.
	silent := v.Ready && !v.Form.Speaks()
	for _, id := range []ctlID{ctlSpeakEngineLabel, ctlSpeakEngineHint, ctlSpeedLabel, ctlVolumeLabel} {
		m[id] = ctlState{hidden: silent}
	}
	m[ctlSpeakLocalHint] = ctlState{hidden: true} // the voices' host knows it; see speechStates
	voiceStates(m, settings.SpeakView{})
	m[ctlSpeakNotChosen] = ctlState{hidden: !v.Ready || silent || v.Form.SpeakEngine != core.SpeakNone}
	for _, g := range choiceGroups() {
		speaking := g.first == ctlSpeakEngine0 || g.first == ctlSpeed0 || g.first == ctlVolume0
		for i, o := range g.options {
			id := g.first + ctlID(i)
			m[id] = ctlState{
				disabled: !v.Ready,
				checked:  v.Ready && g.value(v) == o.Value,
				hidden:   (g.first == ctlEffort0 && effortHidden) || (speaking && silent),
			}
		}
	}
	keyStates(m, nil, false) // the window has the recorder
	m[ctlTakeover] = ctlState{disabled: !v.Ready, checked: v.Form.NeedTakeover}
	m[ctlOverlay] = ctlState{disabled: !v.Ready, checked: v.Form.ShowOverlay}
	m[ctlHTML] = ctlState{disabled: !v.Ready, checked: v.Form.AllowHTML}
	m[ctlHTMLMissing] = ctlState{hidden: true} // see htmlState
	startupStates(m, nil)
	m[ctlSpeakSteps] = ctlState{disabled: !v.Ready, checked: v.Form.SpeakSteps}
	m[ctlSpeakReplies] = ctlState{disabled: !v.Ready, checked: v.Form.SpeakReplies}
	m[ctlSearch] = ctlState{disabled: !v.Ready, text: v.Catalog.Query, setText: true}
	m[ctlModels] = ctlState{disabled: !v.Ready}
	m[ctlLanguage] = ctlState{disabled: !v.Ready, text: v.Form.Language, setText: true}
	m[ctlFollowUp] = ctlState{disabled: !v.Ready, text: v.Form.ContinueWithin, setText: true}
	return m
}

// htmlState is the line under the switch for HTML pages: why they can't be shown here, "" when they
// can. The switch works all the same, as on Linux: what is missing may come later.
func htmlState(why string) ctlState {
	if why == "" {
		return ctlState{setText: true, hidden: true}
	}
	return ctlState{text: copybook.SettingsHTMLMissing(strings.TrimSuffix(why, ".")), setText: true}
}

// settingsClick is a button, radio or checkbox being used; checked is a checkbox's new state.
func settingsClick(m *settings.Model, id ctlID, checked bool) {
	switch id {
	case ctlSave:
		m.Save()
	case ctlDiscard:
		m.Discard()
	case ctlDismiss:
		m.Dismiss()
	case ctlRetry:
		m.RetryModels()
	case ctlTakeover:
		m.Edit(func(f *settings.Form) { f.NeedTakeover = checked })
	case ctlOverlay:
		m.Edit(func(f *settings.Form) { f.ShowOverlay = checked })
	case ctlHTML:
		m.Edit(func(f *settings.Form) { f.AllowHTML = checked })
	case ctlSpeakSteps:
		m.Edit(func(f *settings.Form) { f.SpeakSteps = checked })
	case ctlSpeakReplies:
		m.Edit(func(f *settings.Form) { f.SpeakReplies = checked })
	default:
		for _, g := range choiceGroups() {
			if i := int(id - g.first); i >= 0 && i < len(g.options) {
				// Tabbing into a group clicks its checked choice, which is not an edit.
				if v := g.options[i].Value; v != g.value(m.View()) {
					g.pick(m, v)
				}
				return
			}
		}
	}
}

// settingsText is the user typing in a field.
func settingsText(m *settings.Model, id ctlID, s string) {
	switch id {
	case ctlSearch:
		m.SetQuery(s)
	case ctlLanguage:
		m.Edit(func(f *settings.Form) { f.Language = s })
	case ctlFollowUp:
		m.Edit(func(f *settings.Form) { f.ContinueWithin = s })
	}
}
