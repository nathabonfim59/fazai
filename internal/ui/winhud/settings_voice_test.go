package winhud

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
	"github.com/nathabonfim59/fazai/internal/ui/voice"
)

// testVoices is the demo's voices with what the test decides. A download and a test last until
// the test, or the user, ends them.
type testVoices struct {
	*fake.Voice
	mu       sync.Mutex
	problem  map[core.SpeakEngine]error
	voices   []voice.Voice // nil for the demo's
	calls    []string
	progress func(done, total int64)
	end      chan error
}

func newTestVoices() *testVoices {
	return &testVoices{Voice: fake.NewVoice(), problem: map[core.SpeakEngine]error{core.SpeakLocal: voice.ErrNotDownloaded}, end: make(chan error)}
}

func (h *testVoices) called(what string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		if c == what {
			n++
		}
	}
	return n
}

func (h *testVoices) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

func (h *testVoices) say(what string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, what)
}

func (h *testVoices) fails(e core.SpeakEngine, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.problem[e] = err
}

func (h *testVoices) Status(_ context.Context, e core.SpeakEngine) error {
	h.say("status " + string(e))
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.problem[e]
}

func (h *testVoices) Voices(ctx context.Context, e core.SpeakEngine) ([]voice.Voice, int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.voices != nil {
		return h.voices, 0, nil
	}
	return h.Voice.Voices(ctx, e)
}

func (h *testVoices) wait(ctx context.Context) error {
	select {
	case err := <-h.end:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *testVoices) Test(ctx context.Context, l voice.Line) error {
	h.say("test " + l.Lang + " " + l.Voice)
	defer h.say("silence")
	return h.wait(ctx)
}

func (h *testVoices) Downloaded(context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.problem[core.SpeakLocal] == nil
}

func (h *testVoices) Download(ctx context.Context, progress func(done, total int64)) error {
	h.say("download")
	progress(13_000_000, 65_051_091)
	err := h.wait(ctx)
	if err == nil {
		h.fails(core.SpeakLocal, nil)
	}
	return err
}

func (h *testVoices) Remove(context.Context) error {
	h.say("remove")
	h.fails(core.SpeakLocal, voice.ErrNotDownloaded)
	return nil
}

// voiceForm is the voices without a window: a queue stands for its thread.
type voiceForm struct {
	t     *testing.T
	host  *testVoices
	m     *settings.Model
	sp    *settings.Speech
	queue chan func()
}

func newVoiceForm(t *testing.T) *voiceForm {
	_, m, _ := newForm(t)
	f := &voiceForm{t: t, host: newTestVoices(), m: m, queue: make(chan func(), 64)}
	f.sp = settings.NewSpeech(m, f.host, func(fn func()) bool { f.queue <- fn; return true }, func() {})
	t.Cleanup(f.sp.Close)
	return f
}

func (f *voiceForm) states() map[ctlID]ctlState {
	st := settingsStates(f.m.View())
	speechStates(st, f.sp)
	return st
}

func (f *voiceForm) until(what string, ok func(map[ctlID]ctlState) bool) map[ctlID]ctlState {
	f.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		st := f.states()
		if ok(st) {
			return st
		}
		select {
		case fn := <-f.queue:
			fn()
		case <-timeout:
			f.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (f *voiceForm) use(id ctlID) {
	f.t.Helper()
	if s := f.states()[id]; s.hidden || s.disabled {
		f.t.Fatalf("control %d can't be used: %+v", id, s)
	}
	if !voiceClick(f.sp, id) {
		settingsClick(f.m, id, true)
	}
}

func showing(id ctlID) func(map[ctlID]ctlState) bool {
	return func(m map[ctlID]ctlState) bool { return !m[id].hidden }
}

// Radios of the engine, which follow "Not chosen".
const (
	pickLocal  = ctlSpeakEngine1
	pickSystem = ctlSpeakEngine2
)

// voiceIDs are the controls that need a host.
func voiceIDs() []ctlID {
	out := []ctlID{ctlSpeakLocalHint}
	for id := ctlSpeakProblem; id <= ctlVoicesHidden; id++ {
		out = append(out, id)
	}
	return out
}

func TestVoicesAskNothingBeforeTheyAreWanted(t *testing.T) {
	f := newVoiceForm(t)
	for _, st := range []map[ctlID]ctlState{settingsStates(f.m.View()), f.states()} {
		for _, id := range voiceIDs() {
			if s, ok := st[id]; !ok || !s.hidden {
				t.Errorf("control %d shows with speech off", id)
			}
		}
	}
	f.use(ctlSpeakSteps)
	st := f.states()
	if hint := st[ctlSpeakLocalHint]; hint.hidden || !strings.Contains(hint.text, "65 MB") || !strings.Contains(hint.text, "fazai-voice") {
		t.Errorf("before it is chosen the local model reads %+v", hint)
	}
	if len(f.host.all()) != 0 {
		t.Errorf("asked %q before an engine was chosen", f.host.all())
	}
	settingsClick(f.m, ctlSpeakSteps, false)
	settingsClick(f.m, pickSystem, true)
	f.states()
	time.Sleep(20 * time.Millisecond) // a look would run on its own
	if f.sp.View().On || len(f.host.all()) != 0 {
		t.Errorf("asked %q with speech off", f.host.all())
	}
}

func TestVoiceListsAndTheirTest(t *testing.T) {
	f := newVoiceForm(t)
	f.use(ctlSpeakSteps)
	f.use(pickSystem)
	st := f.until("the voices", showing(ctlVoiceEN))
	if !strings.HasPrefix(st[ctlVoicesHidden].text, "4 voices") {
		t.Errorf("the hidden voices read %q", st[ctlVoicesHidden].text)
	}
	if !st[ctlSpeakDownload].hidden || !st[ctlSpeakModelText].hidden {
		t.Error("the system voice offers the model")
	}
	lists := listsOf(f.m.View(), f.sp.View())
	en, pt := lists[ctlVoiceEN], lists[ctlVoicePT]
	if len(en.rows) != 7 || en.rows[0] != "Default voice" || en.rows[1] != "Alan — en-GB" || en.selected != 0 || len(pt.rows) != 3 {
		t.Fatalf("lists %+v and %+v", en, pt)
	}
	pickRow(f.m, f.sp, ctlVoicePT, pt, 1)
	pickRow(f.m, f.sp, ctlVoicePT, pt, 9)
	if got := f.m.View().Form; got.SpeakVoicePT != "rhvoice/Leticia-F123" || got.SpeakVoiceEN != "" {
		t.Errorf("draft voices %q, %q", got.SpeakVoiceEN, got.SpeakVoicePT)
	}
	if got := listsOf(f.m.View(), f.sp.View())[ctlVoicePT].selected; got != 1 {
		t.Errorf("row %d is selected", got)
	}

	f.use(ctlVoicePTTest)
	st = f.states()
	if s := st[ctlVoicePTTest]; s.text != "Stop" || s.disabled || !st[ctlVoiceENTest].disabled {
		t.Errorf("during a test: %+v, and the other %+v", s, st[ctlVoiceENTest])
	}
	f.use(ctlVoicePTTest)
	st = f.until("the silence", func(m map[ctlID]ctlState) bool { return !m[ctlVoiceENTest].disabled })
	if st[ctlVoicePTTest].text != "Test the Portuguese voice" || f.host.called("test pt rhvoice/Leticia-F123") != 1 || f.host.called("silence") != 1 {
		t.Errorf("after Stop: %+v, %q", st[ctlVoicePTTest], f.host.all())
	}
	f.use(ctlVoiceENTest)
	f.host.end <- errors.New("the sound card is gone")
	st = f.until("the reason", showing(ctlVoiceENErr))
	if !strings.Contains(st[ctlVoiceENErr].text, "the sound card is gone") || !st[ctlVoicePTErr].hidden {
		t.Errorf("a failed test reads %q", st[ctlVoiceENErr].text)
	}
}

func TestModelDownload(t *testing.T) {
	f := newVoiceForm(t)
	f.use(ctlSpeakReplies)
	f.use(pickLocal)
	st := f.until("the offer", showing(ctlSpeakDownload))
	if !strings.HasPrefix(st[ctlSpeakModelText].text, "65 MB from huggingface.co") || st[ctlSpeakDownload].text != "Download" {
		t.Errorf("offered as %q, %q", st[ctlSpeakModelText].text, st[ctlSpeakDownload].text)
	}
	if !st[ctlSpeakTest].hidden || !st[ctlSpeakRemove].hidden || f.host.called("download") != 0 {
		t.Errorf("before the download: %+v, %q", st[ctlSpeakTest], f.host.all())
	}
	had := func(m map[ctlID]ctlState) bool { return m[ctlSpeakModelText].text == "13 of 65 MB" }

	f.use(ctlSpeakDownload)
	st = f.until("the progress", had)
	if st[ctlSpeakCancel].hidden || !st[ctlSpeakDownload].hidden || voiceHeir(ctlSpeakDownload, st) != ctlSpeakCancel {
		t.Errorf("while it runs: Cancel %+v, Download %+v", st[ctlSpeakCancel], st[ctlSpeakDownload])
	}
	f.use(ctlSpeakCancel)
	st = f.until("the cancelling", showing(ctlSpeakDownload))
	if !st[ctlSpeakModelErr].hidden || st[ctlSpeakDownload].text != "Download" {
		t.Errorf("the user's cancel reads as a failure: %+v", st[ctlSpeakModelErr])
	}
	if heir := voiceHeir(ctlSpeakCancel, st); heir != pickLocal {
		t.Errorf("after Cancel the keyboard goes to %d, want the engine", heir)
	}

	f.use(ctlSpeakDownload)
	f.until("the progress", had)
	f.host.end <- errors.New("the network is down")
	st = f.until("the failure", showing(ctlSpeakModelErr))
	if !strings.Contains(st[ctlSpeakModelErr].text, "the network is down") || st[ctlSpeakDownload].hidden || st[ctlSpeakDownload].text != "Retry" {
		t.Errorf("a failure reads %q beside %+v", st[ctlSpeakModelErr].text, st[ctlSpeakDownload])
	}
	f.use(ctlSpeakDownload)
	f.until("the progress", had)
	f.host.end <- nil
	st = f.until("the model", func(m map[ctlID]ctlState) bool { return !m[ctlSpeakTest].hidden && !m[ctlSpeakTest].disabled })
	if st[ctlSpeakRemove].hidden || !st[ctlSpeakDownload].hidden || !st[ctlSpeakModelErr].hidden {
		t.Errorf("with the model: %+v", st[ctlSpeakRemove])
	}
	f.use(ctlSpeakRemove)
	f.until("the removal", showing(ctlSpeakDownload))
	if f.host.called("remove") != 1 || f.host.called("download") != 3 {
		t.Errorf("calls %q", f.host.all())
	}
}

// Without fazai-voice a download would lead nowhere, so there is none, whatever is pressed.
func TestAnEngineThatCannotWorkOffersNoDownload(t *testing.T) {
	f := newVoiceForm(t)
	f.host.fails(core.SpeakLocal, errors.New("the fazai-voice program isn't installed"))
	f.use(ctlSpeakSteps)
	f.use(pickLocal)
	st := f.until("the problem", showing(ctlSpeakProblem))
	if st[ctlSpeakProblem].text != "It can't speak: the fazai-voice program isn't installed." {
		t.Errorf("the problem reads %q", st[ctlSpeakProblem].text)
	}
	for _, id := range []ctlID{ctlSpeakModelText, ctlSpeakDownload, ctlSpeakCancel, ctlSpeakTest, ctlSpeakRemove} {
		if !st[id].hidden {
			t.Errorf("control %d shows", id)
		}
	}
	voiceClick(f.sp, ctlSpeakDownload)
	if f.host.called("download") != 0 {
		t.Error("it downloaded all the same")
	}
	f.host.fails(core.SpeakLocal, voice.ErrNotDownloaded)
	f.use(ctlSpeakAgain)
	f.until("the offer", showing(ctlSpeakDownload))

	f.host.fails(core.SpeakLocal, errors.New("gone"))
	voiceClick(f.sp, ctlSpeakAgain)
	f.until("the other engine", showing(ctlSpeakUseSystem))
	f.use(ctlSpeakUseSystem)
	f.until("the system's voices", showing(ctlVoiceEN))
}

func TestAMissingLanguageCanBeLookedForAgain(t *testing.T) {
	f := newVoiceForm(t)
	f.host.voices = []voice.Voice{{ID: "a", Name: "Ana", Lang: "en-US"}}
	f.use(ctlSpeakSteps)
	f.use(pickSystem)
	st := f.until("the voices", showing(ctlVoiceEN))
	if !st[ctlVoicePT].hidden || !st[ctlVoicePTTest].disabled || st[ctlSpeakAgain].hidden ||
		st[ctlVoicePTNote].text != copybook.Text(copybook.SettingsVoiceNonePort) {
		t.Errorf("without Portuguese: %+v, again %+v", st[ctlVoicePTNote], st[ctlSpeakAgain])
	}
}

func TestOnlyTheDownloadIsAGrant(t *testing.T) {
	for _, id := range voiceIDs() {
		acts, grants := voiceAct(id)
		if want := id == ctlSpeakDownload; grants != want || (grants && !acts) {
			t.Errorf("control %d grants %t", id, grants)
		}
	}
	// A window without voices ignores their buttons, and the keyboard never lands on Download.
	if voiceClick(nil, ctlSpeakDownload) {
		t.Error("a window without voices took a click for them")
	}
	all := map[ctlID]ctlState{}
	for _, id := range voiceIDs() {
		all[id] = ctlState{hidden: id != ctlSpeakDownload}
	}
	for _, id := range voiceIDs()[1:] {
		if voiceHeir(id, all) == ctlSpeakDownload {
			t.Errorf("control %d hands the keyboard to Download", id)
		}
	}
}

func TestButtonsShareALine(t *testing.T) {
	order := settingsControls()
	at := func(id ctlID) int { return slices.IndexFunc(order, func(s ctlSpec) bool { return s.id == id }) }
	if !(at(ctlSpeakModelText) < at(ctlSpeakDownload) && at(ctlSpeakNotChosen) < at(ctlSpeakProblem) && at(ctlVoicesHidden) < at(ctlSpeedLabel)) {
		t.Error("the voices aren't between the engine and the speed, or the size comes after Download")
	}
	// Windows names a list after the text made just before it.
	made := creationOrder(order)
	for _, l := range voiceLists() {
		if i := slices.IndexFunc(made, func(s ctlSpec) bool { return s.id == l.list }); made[i-1].id != l.label {
			t.Errorf("list %d is named by control %d", l.list, made[i-1].id)
		}
	}
	shown := func(id ctlID) bool { return false }
	one := scale{dpi: baseDPI}
	wide := layoutSettings(900, one, 16, 20, shown, fixedMeasure{}).rects
	if wide[ctlSpeakTest].y0 != wide[ctlSpeakRemove].y0 || wide[ctlSpeakTest].x1 >= wide[ctlSpeakRemove].x0 {
		t.Errorf("Test %+v and Remove %+v", wide[ctlSpeakTest], wide[ctlSpeakRemove])
	}
	narrow := layoutSettings(200, one, 16, 20, shown, fixedMeasure{}).rects
	for id := ctlSpeakDownload; id < ctlSpeakRemove; id++ {
		a, b := narrow[id], narrow[id+1]
		if b.y0 < a.y1 && b.x0 < a.x1 {
			t.Errorf("buttons %d and %d overlap: %+v, %+v", id, id+1, a, b)
		}
	}
	if h, m := wide[ctlVoiceEN].h(), wide[ctlModels].h(); h >= m {
		t.Errorf("a voice list is %d high, the models %d", h, m)
	}
}
