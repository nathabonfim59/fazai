package winhud

import (
	"cmp"
	"slices"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// The voices in the settings window of Windows and macOS: which there are, a test of each, and
// the local model's download. What shows when is settings.SpeakView's to say, as on Linux.

// addVoiceControls lists what follows the choice of engine.
func addVoiceControls(add func(ctlID, ctlKind, string)) {
	text := copybook.Text
	add(ctlSpeakNotChosen, kindText, text(copybook.SettingsSpeakNotChosen))
	add(ctlSpeakProblem, kindText, "")
	add(ctlSpeakAgain, kindButton, text(copybook.SettingsSpeakLookAgain))
	add(ctlSpeakUseSystem, kindButton, text(copybook.SettingsSpeakUseSystem))

	add(ctlSpeakModelText, kindText, "")
	add(ctlSpeakModelErr, kindText, "")
	add(ctlSpeakDownload, kindButton, text(copybook.SettingsSpeakDownload))
	add(ctlSpeakCancel, kindButton, text(copybook.SettingsSpeakStopDownload))
	add(ctlSpeakTest, kindButton, text(copybook.SettingsSpeakTestModel))
	add(ctlSpeakRemove, kindButton, text(copybook.SettingsSpeakRemove))

	for _, l := range voiceLists() {
		add(l.label, kindText, l.title)
		add(l.hint, kindText, text(l.about))
		add(l.list, kindList, "")
		add(l.note, kindText, "")
		add(l.err, kindText, "")
		add(l.test, kindButton, text(l.testText))
	}
	add(ctlVoicesHidden, kindText, "")
}

// nativeVoices is one language's list and what goes with it.
type nativeVoices struct {
	lang                               string
	label, hint, list, note, err, test ctlID
	title                              string // with its mnemonic
	about, none, testText              copybook.Key
	of                                 func(settings.SpeakView) settings.VoiceList
}

func voiceLists() []nativeVoices {
	return []nativeVoices{
		{voice.English, ctlVoiceENLabel, ctlVoiceENHint, ctlVoiceEN, ctlVoiceENNote, ctlVoiceENErr, ctlVoiceENTest,
			mnemonic(copybook.Text(copybook.SettingsVoiceEnglish), 'o'), copybook.SettingsVoiceEnglishHint,
			copybook.SettingsVoiceNoneEnglish, copybook.SettingsVoiceTestEnglish,
			func(v settings.SpeakView) settings.VoiceList { return v.English }},
		{voice.Portuguese, ctlVoicePTLabel, ctlVoicePTHint, ctlVoicePT, ctlVoicePTNote, ctlVoicePTErr, ctlVoicePTTest,
			copybook.Text(copybook.SettingsVoicePortuguese), copybook.SettingsVoicePortHint,
			copybook.SettingsVoiceNonePort, copybook.SettingsVoiceTestPort,
			func(v settings.SpeakView) settings.VoiceList { return v.Portuguese }},
	}
}

// voiceStates adds what the voices show. The zero view hides them all.
func voiceStates(m map[ctlID]ctlState, v settings.SpeakView) {
	text := copybook.Text
	say := func(id ctlID, s string) { m[id] = ctlState{text: s, setText: true, hidden: s == ""} }
	test := func(id ctlID, t settings.TestButton, label copybook.Key) {
		if t.Stop {
			label = copybook.SettingsVoiceStop
		}
		m[id] = ctlState{text: text(label), setText: true, hidden: !t.Shown, disabled: !t.On}
	}
	none := false
	for _, l := range voiceLists() {
		list := l.of(v)
		none = none || list.None
		m[l.label], m[l.hint] = ctlState{hidden: !list.Shown}, ctlState{hidden: !list.Shown}
		m[l.list] = ctlState{hidden: !list.Shown || len(list.Voices) == 0}
		note := list.Note
		if list.None {
			note = text(l.none)
		}
		say(l.note, note)
		say(l.err, list.Err)
		test(l.test, list.Test, l.testText)
	}
	say(ctlVoicesHidden, v.Hidden)

	say(ctlSpeakProblem, v.Problem)
	m[ctlSpeakAgain] = ctlState{hidden: !v.Again && !none, disabled: !v.AgainOn}
	m[ctlSpeakUseSystem] = ctlState{hidden: !v.UseSystem}
	if !v.Model {
		v.ModelText, v.ModelErr, v.Download, v.Cancel, v.Remove, v.Listen = "", "", false, false, false, settings.TestButton{}
	}
	say(ctlSpeakModelText, v.ModelText)
	say(ctlSpeakModelErr, v.ModelErr)
	label := copybook.SettingsSpeakDownload
	if v.ModelErr != "" {
		label = copybook.SettingsModelsRetry
	}
	m[ctlSpeakDownload] = ctlState{text: text(label), setText: true, hidden: !v.Download}
	m[ctlSpeakCancel] = ctlState{hidden: !v.Cancel, disabled: !v.CancelOn}
	m[ctlSpeakRemove] = ctlState{hidden: !v.Remove}
	test(ctlSpeakTest, v.Listen, copybook.SettingsSpeakTestModel)
}

// speechStates is voiceStates for a window's voices, nil without a host, and what the local model
// brings, which shows before it is chosen.
func speechStates(m map[ctlID]ctlState, sp *settings.Speech) settings.SpeakView {
	if sp == nil {
		return settings.SpeakView{}
	}
	sp.Refresh()
	v, model := sp.View(), sp.Model()
	voiceStates(m, v)
	m[ctlSpeakLocalHint] = ctlState{text: copybook.SettingsSpeakLocalNative(model.Size, model.Source), setText: true, hidden: !v.On}
	return v
}

// listsOf is every list's rows.
func listsOf(v settings.View, sv settings.SpeakView) map[ctlID]modelList {
	m := map[ctlID]modelList{ctlModels: modelsOf(v)}
	for _, l := range voiceLists() {
		list := l.of(sv)
		if len(list.Voices) == 0 {
			m[l.list] = modelList{selected: -1}
			continue
		}
		rows := modelList{rows: []string{copybook.Text(copybook.SettingsVoiceDefault)}, ids: []string{""}}
		for _, o := range list.Voices {
			rows.rows, rows.ids = append(rows.rows, o.Name+" — "+o.Lang), append(rows.ids, o.ID)
		}
		rows.selected = slices.Index(rows.ids, list.Chosen)
		m[l.list] = rows
	}
	return m
}

// pickRow is a row of a list being chosen, which is an edit of the draft.
func pickRow(m *settings.Model, sp *settings.Speech, id ctlID, from modelList, row int) {
	if row < 0 || row >= len(from.ids) || row == from.selected {
		return
	}
	if id == ctlModels {
		m.SetModel(from.ids[row])
		return
	}
	for _, l := range voiceLists() {
		if l.list == id && sp != nil {
			sp.SetVoice(l.lang, from.ids[row])
		}
	}
}

// voiceAct reports whether using a control does something at once instead of changing the draft.
// Fetching a model is a grant (see pluginAccess): only the user's own click or key may start it.
func voiceAct(id ctlID) (acts, grants bool) {
	switch id {
	case ctlSpeakDownload:
		return true, true
	case ctlSpeakRemove, ctlSpeakTest, ctlVoiceENTest, ctlVoicePTTest, ctlStart:
		return true, false
	}
	return false, false
}

// voiceClick is one of the voices' buttons being used; it reports whether id is one.
func voiceClick(sp *settings.Speech, id ctlID) bool {
	if id < ctlSpeakProblem || id > ctlVoicesHidden || sp == nil {
		return false
	}
	switch id {
	case ctlSpeakAgain:
		sp.Look()
	case ctlSpeakUseSystem:
		sp.UseSystem()
	case ctlSpeakDownload:
		sp.Download()
	case ctlSpeakCancel:
		sp.CancelDownload()
	case ctlSpeakRemove:
		sp.Remove()
	case ctlSpeakTest, ctlVoiceENTest:
		sp.Test(voice.English)
	case ctlVoicePTTest:
		sp.Test(voice.Portuguese)
	}
	return true
}

// voiceHeir is the control that takes the keyboard from one of the voices' that went away or was
// turned off, 0 for any other. It is never Download, which a second press of Enter would start.
func voiceHeir(had ctlID, m map[ctlID]ctlState) ctlID {
	usable := func(id ctlID) bool { s, ok := m[id]; return ok && !s.hidden && !s.disabled }
	if had < ctlSpeakProblem || had > ctlVoicesHidden || usable(had) {
		return 0
	}
	for _, id := range []ctlID{ctlSpeakCancel, ctlSpeakTest} {
		if usable(id) {
			return id
		}
	}
	var engine ctlID
	for i := range speakEngineOptions() {
		if id := ctlSpeakEngine0 + ctlID(i); m[id].checked && usable(id) {
			engine = id
		}
	}
	return cmp.Or(engine, ctlSpeakSteps)
}
