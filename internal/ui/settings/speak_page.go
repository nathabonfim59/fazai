//go:build linux

package settings

import (
	"slices"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// voiceListMaxH caps a voice list at four plain rows; a longer one scrolls inside it.
const voiceListMaxH = 4 * style.RowH

// speakGroup is the page's Voice group. What the user chooses is a draft like the rest of the
// page; downloading, removing and testing happen at once, because they are no settings.
type speakGroup struct {
	page  *Page
	panel *voice.Panel
	model voice.Model

	box            *gtk.Box
	steps, replies *gtk.Switch
	engine         *choice
	speed, volume  *choice

	notChosen, problem, install *gtk.Label
	useSystem, again            *gtk.Button

	modelText, modelErr              *gtk.Label
	bar                              *gtk.ProgressBar
	download, cancel, remove, listen *gtk.Button

	english, portuguese *voiceList
	hidden              *gtk.Label

	// Each row with the hairline over it, so that a hidden row leaves no line behind.
	engineRow, modelRow, hiddenRow, speedRow, volumeRow *gtk.Box
}

func newSpeakGroup(p *Page, h voice.Host) *speakGroup {
	g := &speakGroup{page: p, model: h.Model()}
	g.panel = voice.NewPanel(h, p.post, g.render)

	g.steps = p.newSwitch(copybook.SettingsSpeakSteps, copybook.SettingsSpeakStepsHint,
		func(f *Form, on bool) { f.SpeakSteps = on })
	g.replies = p.newSwitch(copybook.SettingsSpeakReplies, copybook.SettingsSpeakRepliesHint,
		func(f *Form, on bool) { f.SpeakReplies = on })
	g.speed = p.newChoice(copybook.SettingsSpeed, copybook.SettingsSpeedHint, SpeedOptions(), (*Form).SetSpeed)
	g.volume = p.newChoice(copybook.SettingsVolume, copybook.SettingsVolumeHint, VolumeOptions(), (*Form).SetVolume)
	g.english = g.newVoiceList(voice.English, copybook.SettingsVoiceEnglish, copybook.SettingsVoiceEnglishHint)
	g.portuguese = g.newVoiceList(voice.Portuguese, copybook.SettingsVoicePortuguese, copybook.SettingsVoicePortHint)
	g.hidden = newWrapped("", style.ClassDescription)
	hidden := gtk.NewBox(gtk.OrientationVertical, 0)
	hidden.AddCSSClass(style.ClassRow)
	hidden.Append(withIcon(icon.Info, g.hidden))

	g.engineRow = underHairline(g.buildEngine())
	g.modelRow = underHairline(g.buildModel())
	g.hiddenRow = underHairline(hidden)
	g.speedRow = underHairline(inlineRow(icon.Effort, copybook.SettingsSpeed, copybook.SettingsSpeedHint, g.speed.box))
	g.volumeRow = underHairline(inlineRow(icon.Sound, copybook.SettingsVolume, copybook.SettingsVolumeHint, g.volume.box))

	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass(style.ClassCard)
	card.Append(inlineRow(icon.Sound, copybook.SettingsSpeakSteps, copybook.SettingsSpeakStepsHint, g.steps))
	card.Append(underHairline(inlineRow(icon.Chat, copybook.SettingsSpeakReplies, copybook.SettingsSpeakRepliesHint, g.replies)))
	for _, r := range []*gtk.Box{g.engineRow, g.modelRow, g.english.row, g.portuguese.row, g.hiddenRow, g.speedRow, g.volumeRow} {
		card.Append(r)
	}
	g.box = gtk.NewBox(gtk.OrientationVertical, style.LabelGap)
	g.box.Append(heading(copybook.SettingsGroupVoice))
	g.box.Append(card)
	return g
}

func underHairline(row gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	b.Append(hairline())
	b.Append(row)
	return b
}

// buildEngine is the choice of what speaks. Both are explained before either is chosen.
func (g *speakGroup) buildEngine() *gtk.Box {
	g.engine = g.page.newChoice(copybook.SettingsSpeakEngine, copybook.SettingsSpeakEngineHint, SpeakEngineOptions(),
		func(f *Form, v string) { f.SetSpeakEngine(core.SpeakEngine(v)) })
	g.notChosen = newWrapped(copybook.Text(copybook.SettingsSpeakNotChosen), style.ClassStrong)
	g.problem = newWrapped("", style.ClassDescription, style.ClassWarn)
	g.install = newWrapped(copybook.Text(copybook.SettingsSpeakInstall), style.ClassDescription)
	g.useSystem = g.button(copybook.SettingsSpeakUseSystem, copybook.SettingsSpeakSystemMeans, g.onUseSystem)
	g.again = g.button(copybook.SettingsSpeakLookAgain, copybook.SettingsSpeakEngine, func() { g.act(g.panel.Look) })

	text := rowText(copybook.SettingsSpeakEngine, copybook.SettingsSpeakEngineHint)
	text.Append(newWrapped(copybook.SettingsSpeakLocalMeans(g.model.Size, g.model.Source), style.ClassDescription))
	text.Append(newWrapped(copybook.Text(copybook.SettingsSpeakSystemMeans), style.ClassDescription))

	inner := gtk.NewBox(gtk.OrientationVertical, style.Space8)
	inner.Append(text)
	inner.Append(g.engine.box)
	inner.Append(g.notChosen)
	inner.Append(g.problem)
	inner.Append(g.install)
	inner.Append(buttons(g.again, g.useSystem))
	r := gtk.NewBox(gtk.OrientationVertical, 0)
	r.AddCSSClass(style.ClassRow)
	r.Append(withIcon(icon.Mic, inner))
	return r
}

// buildModel is the local model: what a download brings, how far it is, and its test.
func (g *speakGroup) buildModel() *gtk.Box {
	g.modelText = newWrapped("", style.ClassDescription, style.ClassTabular)
	g.modelErr = newWrapped("", style.ClassDescription, style.ClassWarn)
	g.bar = gtk.NewProgressBar()
	g.bar.AddCSSClass(style.ClassMeter)
	describe(g.bar, copybook.Text(copybook.SettingsSpeakProgress), g.model.Name)
	g.download = g.button(copybook.SettingsSpeakDownload, "", func() { g.act(g.panel.Download) })
	g.cancel = g.button(copybook.SettingsSpeakCancel, copybook.SettingsSpeakProgress, func() { g.act(g.panel.CancelDownload) })
	g.remove = g.button(copybook.SettingsSpeakRemove, "", func() { g.act(g.panel.Remove) })
	g.listen = g.testButton(voice.English, copybook.SettingsSpeakLocal)

	inner := gtk.NewBox(gtk.OrientationVertical, style.Space8)
	text := gtk.NewBox(gtk.OrientationVertical, style.Space2)
	text.Append(newWrapped(g.model.Name, style.ClassRowTitle))
	text.Append(g.modelText)
	inner.Append(text)
	inner.Append(g.bar)
	inner.Append(g.modelErr)
	inner.Append(buttons(g.download, g.cancel, g.listen, g.remove))
	r := gtk.NewBox(gtk.OrientationVertical, 0)
	r.AddCSSClass(style.ClassRow)
	r.Append(withIcon(icon.Agent, inner))
	return r
}

func buttons(list ...*gtk.Button) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	for _, x := range list {
		b.Append(x)
	}
	return b
}

func (g *speakGroup) button(label, about copybook.Key, press func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(copybook.Text(label))
	b.SetVAlign(gtk.AlignCenter)
	description := g.model.Name
	if about != "" {
		description = copybook.Text(about)
	}
	describe(b, copybook.Text(label), description)
	b.ConnectClicked(press)
	return b
}

// testButton says a line in lang, and silences it while it is heard.
func (g *speakGroup) testButton(lang string, of copybook.Key) *gtk.Button {
	return g.button(copybook.SettingsVoiceTest, of, func() {
		g.act(func() {
			if g.panel.View().Testing != "" {
				g.panel.StopTest()
			} else {
				g.panel.Test(g.page.st.form.testLine(lang))
			}
		})
	})
}

// act runs a press that is no edit of the draft.
func (g *speakGroup) act(do func()) {
	if g.page.st.closed || g.page.st.form == nil {
		return
	}
	do()
	g.render()
}

func (g *speakGroup) onUseSystem() {
	p := g.page
	if p.st.closed || p.st.form == nil {
		return
	}
	p.st.form.SetSpeakEngine(core.SpeakSystem)
	p.st.edited()
	p.load()
	p.refresh()
	p.render()
}

// load sets the switches and choices from the form; the page is syncing meanwhile.
func (g *speakGroup) load(f *Form) {
	g.steps.SetActive(f.SpeakSteps)
	g.replies.SetActive(f.SpeakReplies)
	g.engine.set(string(f.SpeakEngine))
	g.speed.set(f.Speed())
	g.volume.set(f.Volume())
}

// refresh points the panel at the draft's engine. While nothing is read aloud nothing is asked,
// so a page that is only looked at never starts speech-dispatcher.
func (g *speakGroup) refresh() {
	f := g.page.st.form
	if f == nil {
		return
	}
	engine := core.SpeakNone
	if f.Speaks() {
		engine = f.SpeakEngine
	}
	g.panel.Show(engine)
}

// render shows the draft and the panel, and hands focus on when the focused button goes away.
func (g *speakGroup) render() {
	f := g.page.st.form
	if f == nil || g.page.st.closed {
		return
	}
	pressed := []*gtk.Button{g.useSystem, g.again, g.download, g.cancel, g.remove, g.listen, g.english.test, g.portuguese.test}
	at := slices.IndexFunc(pressed, func(b *gtk.Button) bool { return b.IsFocus() })

	v := g.panel.View()
	on, local := f.Speaks(), f.SpeakEngine == core.SpeakLocal
	system := f.SpeakEngine == core.SpeakSystem
	busy := v.Downloading || v.Removing

	setShown(g.engineRow, on)
	setShown(g.notChosen, f.SpeakEngine == core.SpeakNone)
	setLabelText(g.problem, copybook.SettingsSpeakProblem(v.Problem))
	setShown(g.problem, v.Problem != "")
	setShown(g.install, system && v.Problem != "")
	setShown(g.again, v.Problem != "")
	setSensitive(g.again, !v.Looking)
	setShown(g.useSystem, local && v.Problem != "")

	setShown(g.modelRow, on && local && (v.Problem == "" || v.Downloaded || busy))
	text := modelText(v, g.model)
	if !v.Looked && !busy {
		text = copybook.Text(copybook.SettingsSpeakLooking)
	}
	setLabelText(g.modelText, text)
	setShown(g.bar, v.Downloading)
	if v.Total > 0 {
		g.bar.SetFraction(float64(v.Done) / float64(v.Total))
	}
	why := ""
	switch {
	case v.ModelErr != "":
		why = copybook.SettingsSpeakModelFailed(v.ModelErr)
	case v.TestErr != "":
		why = copybook.SettingsVoiceTestFailed(v.TestErr)
	}
	setLabelText(g.modelErr, why)
	setShown(g.modelErr, why != "")
	setShown(g.download, v.NotDownloaded && !busy)
	setShown(g.cancel, v.Downloading)
	setSensitive(g.cancel, !v.Cancelling)
	setShown(g.remove, v.Downloaded && !busy)
	setShown(g.listen, v.Downloaded && !busy)
	g.renderTest(g.listen, v, voice.English, v.Ready())

	g.english.render(f, v, on && system && v.Problem == "")
	g.portuguese.render(f, v, on && system && v.Problem == "")
	setLabelText(g.hidden, copybook.SettingsVoicesHidden(v.Hidden))
	setShown(g.hiddenRow, on && system && v.Problem == "" && v.Hidden > 0)
	setShown(g.speedRow, on)
	setShown(g.volumeRow, on)

	if at < 0 || usable(pressed[at]) {
		return
	}
	next := []*gtk.Button{g.cancel, g.download, g.listen}
	for _, b := range g.engine.buttons {
		if b.Active() {
			next = append(next, &b.Button)
		}
	}
	next = append(next, &g.engine.buttons[0].Button)
	for _, b := range next {
		if usable(b) && b.GrabFocus() {
			return
		}
	}
}

func usable(b *gtk.Button) bool { return b.IsVisible() && b.IsSensitive() }

// renderTest shows Stop on the button of the test being heard, and turns the others off.
func (g *speakGroup) renderTest(b *gtk.Button, v voice.View, lang string, ready bool) {
	label := copybook.SettingsVoiceTest
	if v.Testing == lang {
		label = copybook.SettingsVoiceStop
	}
	if text := copybook.Text(label); b.Label() != text {
		b.SetLabel(text)
		b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
	}
	setSensitive(b, v.Testing == lang || (ready && v.Testing == ""))
}

// voiceList is one language's voices, the engine's default first, with a test of the chosen one.
type voiceList struct {
	group  *speakGroup
	lang   string
	row    *gtk.Box // with its hairline
	note   *gtk.Label
	err    *gtk.Label
	test   *gtk.Button
	list   *gtk.Box
	scroll *gtk.ScrolledWindow
	voices []voice.Voice
	rows   []*modelPickerRow
}

func (g *speakGroup) newVoiceList(lang string, title, hint copybook.Key) *voiceList {
	l := &voiceList{group: g, lang: lang}
	l.note = newWrapped("", style.ClassDescription)
	l.err = newWrapped("", style.ClassDescription, style.ClassWarn)
	l.test = g.testButton(lang, title)
	l.list = gtk.NewBox(gtk.OrientationVertical, 0)
	l.scroll = gtk.NewScrolledWindow()
	l.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	l.scroll.SetPropagateNaturalHeight(true)
	l.scroll.SetMaxContentHeight(voiceListMaxH)
	l.scroll.SetChild(l.list)

	top := gtk.NewBox(gtk.OrientationHorizontal, style.Space16)
	text := rowText(title, hint)
	text.SetHExpand(true)
	top.Append(text)
	top.Append(l.test)
	inner := gtk.NewBox(gtk.OrientationVertical, style.Space8)
	inner.Append(top)
	inner.Append(l.note)
	inner.Append(l.scroll)
	inner.Append(l.err)
	r := gtk.NewBox(gtk.OrientationVertical, 0)
	r.AddCSSClass(style.ClassRow)
	r.Append(withIcon(icon.Sound, inner))
	l.row = underHairline(r)
	return l
}

func (l *voiceList) render(f *Form, v voice.View, shown bool) {
	setShown(l.row, shown)
	if !shown {
		return
	}
	l.fill(voice.In(v.Voices, l.lang))
	chosen := f.voiceOf(l.lang)
	for _, r := range l.rows {
		setRowSelected(r, r.id == chosen)
	}
	note := voiceNote(v, l.lang, chosen)
	if !v.Looked {
		note = copybook.Text(copybook.SettingsSpeakLooking)
	}
	setLabelText(l.note, note)
	setShown(l.note, note != "")
	setShown(l.scroll, len(l.voices) > 0)
	setLabelText(l.err, copybook.SettingsVoiceTestFailed(v.TestErr))
	setShown(l.err, v.TestErr != "" && v.TestOf == l.lang)
	l.group.renderTest(l.test, v, l.lang, v.Ready() && len(l.voices) > 0)
}

// fill makes the rows, unless the voices are the ones already there: a focused row stays.
func (l *voiceList) fill(voices []voice.Voice) {
	if slices.Equal(voices, l.voices) {
		return
	}
	for _, r := range l.rows {
		l.list.Remove(r.btn)
	}
	l.voices, l.rows = voices, nil
	if len(voices) == 0 {
		return
	}
	l.add("", copybook.Text(copybook.SettingsVoiceDefault), "")
	for _, v := range voices {
		l.add(v.ID, v.Name, v.Lang)
	}
	// As in modelPicker.syncRows: the page's own scroller gives this one its minimum height only.
	_, natural, _, _ := l.list.Measure(gtk.OrientationVertical, -1)
	l.scroll.SetMinContentHeight(min(max(natural, 0), voiceListMaxH))
}

func (l *voiceList) add(id, title, meta string) {
	r := &modelPickerRow{id: id, btn: gtk.NewToggleButton()}
	r.btn.AddCSSClass(style.ClassRow)
	r.mark = newLabel(copybook.Text(copybook.SettingsSelectedMark))
	r.mark.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateHidden}, []coreglib.Value{*coreglib.NewValue(true)})
	r.mark.SetOpacity(0)
	r.title = newLabel(title, style.ClassRowTitle)
	r.title.SetHExpand(true)
	r.title.SetEllipsize(pango.EllipsizeEnd)
	r.meta = newLabel(meta, style.ClassMeta)
	inner := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	inner.Append(r.mark)
	inner.Append(r.title)
	inner.Append(r.meta)
	r.btn.SetChild(inner)
	name := title
	if meta != "" {
		name += ", " + meta
	}
	about := copybook.SettingsVoiceEnglish
	if l.lang == voice.Portuguese {
		about = copybook.SettingsVoicePortuguese
	}
	describe(r.btn, name, copybook.Text(about))
	r.btn.ConnectClicked(func() {
		p := l.group.page
		if p.st.closed || p.st.form == nil {
			return
		}
		p.st.form.setVoice(l.lang, id)
		p.st.edited()
		p.refresh()
		p.render() // also presses the row again when it was the chosen one
	})
	l.rows = append(l.rows, r)
	l.list.Append(r.btn)
}
