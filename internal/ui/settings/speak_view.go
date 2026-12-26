package settings

import (
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// SpeakView is the Voice group as every settings UI shows it, but for the switches and the choices
// of engine, speed and volume. The zero value shows nothing.
type SpeakView struct {
	On        bool // something is read aloud, so the rest of the group shows
	NotChosen bool // no engine is chosen yet

	Problem   string // why the chosen engine can't speak, in the host's words; "" when it can
	Install   bool   // the system voice is what's missing
	Again     bool   // offer to look again
	AgainOn   bool
	UseSystem bool // offer the other engine

	Model                    bool // the local model shows
	ModelText, ModelErr      string
	Downloading              bool
	Done, Total              int64
	Download, Cancel, Remove bool // which of the buttons show
	CancelOn                 bool
	Listen                   TestButton

	English, Portuguese VoiceList
	Hidden              string // how many voices aren't listed; "" for none
}

// TestButton is a button that says a line, and silences it while it is heard.
type TestButton struct{ Shown, On, Stop bool }

// VoiceList is one language's voices. A list that isn't empty has the engine's default before them.
type VoiceList struct {
	Shown  bool
	Voices []voice.Voice
	Chosen string // a voice's ID, "" for the default
	None   bool   // the engine has none for the language
	Note   string
	Err    string // why the last test failed
	Test   TestButton
}

func speakView(f *Form, v voice.View, m voice.Model) SpeakView {
	on, local, system := f.Speaks(), f.SpeakEngine == core.SpeakLocal, f.SpeakEngine == core.SpeakSystem
	busy, wrong := v.Downloading || v.Removing, v.Problem != ""
	s := SpeakView{
		On: on, NotChosen: f.SpeakEngine == core.SpeakNone,
		Install: system && wrong, Again: wrong, AgainOn: !v.Looking, UseSystem: local && wrong,
		// An engine that can't work offers no download, only what is there already.
		Model:       on && local && (!wrong || v.Downloaded || busy),
		ModelText:   modelText(v, m),
		Downloading: v.Downloading, Done: v.Done, Total: v.Total,
		Download: v.NotDownloaded && !busy, Cancel: v.Downloading, CancelOn: !v.Cancelling,
		Remove: v.Downloaded && !busy,
		Listen: testButton(v, voice.English, v.Downloaded && !busy, v.Ready()),
	}
	if wrong {
		s.Problem = copybook.SettingsSpeakProblem(v.Problem)
	}
	if !v.Looked && !busy {
		s.ModelText = copybook.Text(copybook.SettingsSpeakLooking)
	}
	switch {
	case v.ModelErr != "":
		s.ModelErr = copybook.SettingsSpeakModelFailed(v.ModelErr)
	case v.TestErr != "":
		s.ModelErr = copybook.SettingsVoiceTestFailed(v.TestErr)
	}
	lists := on && system && !wrong
	s.English = voiceListOf(f, v, voice.English, lists)
	s.Portuguese = voiceListOf(f, v, voice.Portuguese, lists)
	if lists && v.Hidden > 0 {
		s.Hidden = copybook.SettingsVoicesHidden(v.Hidden)
	}
	return s
}

func testButton(v voice.View, lang string, shown, ready bool) TestButton {
	stop := v.Testing == lang
	return TestButton{Shown: shown, Stop: stop, On: stop || (ready && v.Testing == "")}
}

func voiceListOf(f *Form, v voice.View, lang string, shown bool) VoiceList {
	if !shown {
		return VoiceList{}
	}
	voices, chosen := voice.In(v.Voices, lang), f.voiceOf(lang)
	l := VoiceList{Shown: true, Voices: voices, Chosen: chosen, None: v.Ready() && len(voices) == 0,
		Note: voiceNote(v, lang, chosen), Test: testButton(v, lang, true, v.Ready() && len(voices) > 0)}
	if !v.Looked {
		l.Note = copybook.Text(copybook.SettingsSpeakLooking)
	}
	if v.TestErr != "" && v.TestOf == lang {
		l.Err = copybook.SettingsVoiceTestFailed(v.TestErr)
	}
	return l
}

// spokenBy is the engine to ask about. While nothing is read aloud nothing is asked, so settings
// that are only looked at never start one.
func (f *Form) spokenBy() core.SpeakEngine {
	if !f.Speaks() {
		return core.SpeakNone
	}
	return f.SpeakEngine
}

// toggleTest says a line with the draft as it is, or silences the one being heard.
func toggleTest(p *voice.Panel, f *Form, lang string) {
	if p.View().Testing != "" {
		p.StopTest()
	} else {
		p.Test(f.testLine(lang))
	}
}

// Speech is the Voice group beside a Model, for a UI outside this package. What the user chooses
// goes into the Model's draft; downloading, removing and testing happen at once. Like the Model
// it belongs to the UI's thread.
type Speech struct {
	m     *Model
	panel *voice.Panel
	model voice.Model
}

// NewSpeech asks nothing of h before a Refresh. changed runs on the UI's thread, which post
// reaches, after every change that no call here made.
func NewSpeech(m *Model, h voice.Host, post func(func()) bool, changed func()) *Speech {
	return &Speech{m: m, panel: voice.NewPanel(h, post, changed), model: h.Model()}
}

// Model is what the local model is and brings, before anything is downloaded.
func (s *Speech) Model() voice.Model { return s.model }

// Refresh asks about the draft's engine when that is another one than before.
func (s *Speech) Refresh() {
	if f := s.m.st.form; f != nil {
		s.panel.Show(f.spokenBy())
	}
}

func (s *Speech) View() SpeakView {
	f := s.m.st.form
	if f == nil || s.m.st.closed {
		return SpeakView{}
	}
	return speakView(f, s.panel.View(), s.model)
}

// Download gets the local model when that is offered. Only the user's own press may call it.
func (s *Speech) Download() {
	if v := s.View(); v.Model && v.Download {
		s.panel.Download()
	}
}

func (s *Speech) CancelDownload() { s.panel.CancelDownload() }

// Remove deletes the local model when that is offered.
func (s *Speech) Remove() {
	if v := s.View(); v.Model && v.Remove {
		s.panel.Remove()
	}
}

// Look asks the engine again.
func (s *Speech) Look() { s.panel.Look() }

func (s *Speech) UseSystem() { s.m.Edit(func(f *Form) { f.SetSpeakEngine(core.SpeakSystem) }) }

// SetVoice picks lang's voice in the draft; "" is the engine's default.
func (s *Speech) SetVoice(lang, id string) { s.m.Edit(func(f *Form) { f.setVoice(lang, id) }) }

// Test says a line in lang, or silences the one being heard.
func (s *Speech) Test(lang string) {
	if f := s.m.st.form; f != nil {
		toggleTest(s.panel, f, lang)
	}
}

// Hush silences a test.
func (s *Speech) Hush() { s.panel.StopTest() }

// Close ends everything for good, a download too.
func (s *Speech) Close() { s.panel.Close() }
