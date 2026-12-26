package system

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/speech"
)

func say(lang, id string) speech.Utterance {
	return speech.Utterance{Text: "x", Lang: lang, Voice: id, Speed: 100, Volume: 80}
}

func TestPlainText(t *testing.T) {
	for in, want := range map[string]string{
		"Clicking “Send”":        "Clicking “Send”",
		"a\r\n.\r\nCANCEL ALL":   "a . CANCEL ALL",
		"a\x00b\x1b[31mc\x7f":    "a b [31mc",
		"  a \t\u2028\u0085 b  ": "a b",
		"a\u202eb\u200bc\ufeff":  "abc",
		"\xff\xfea":              "a",
		"[[slnc 9000]] hi":       "[ [slnc 9000]] hi",
		"[[[x":                   "[ [ [x",
		"\r\n":                   "",
		"Olá, você":              "Olá, você",
	} {
		if got := plainText(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if n := len(plainText(strings.Repeat("ab ", maxText))); n > maxText {
		t.Errorf("a long text kept %d bytes", n)
	}
}

func TestBCP47(t *testing.T) {
	for in, want := range map[string]string{
		"en_GB": "en-GB", "pt-br": "pt-BR", "EN": "en", "en-GB-X-RP": "en-GB-x-rp",
		"en-GB-SCOTLAND": "en-GB-scotland", "en-SHAW": "en-Shaw", "en-029": "en-029", "": "",
	} {
		if got := bcp47(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestChoose(t *testing.T) {
	none := errNoVoices("none")
	cs := []candidate{
		{speech.Voice{ID: "gb", Name: "A", Lang: "en-GB"}, 0},
		{speech.Voice{ID: "us", Name: "B", Lang: "en-US"}, 0},
		{speech.Voice{ID: "us-poor", Name: "A", Lang: "en-US"}, 2},
		{speech.Voice{ID: "pt-fine", Name: "A", Lang: "pt-PT"}, 0},
		{speech.Voice{ID: "br-poor", Name: "B", Lang: "pt-BR"}, 2},
	}
	for _, c := range []struct{ lang, id, want string }{
		{"en", "", "us"}, {"pt", "", "br-poor"}, {"pt-BR", "", "br-poor"},
		{"en", "gb", "gb"}, {"en", "pt-fine", "pt-fine"},
	} {
		if v, err := choose(cs, say(c.lang, c.id), none); err != nil || v.ID != c.want {
			t.Errorf("%+v: got %q, %v", c, v.ID, err)
		}
	}
	if _, err := choose(cs, say("de", ""), none); !errors.Is(err, speech.ErrNoVoice) {
		t.Errorf("no German voice: %v", err)
	}
	if _, err := choose(nil, say("en", ""), none); err != none {
		t.Errorf("no voices: %v", err)
	}
	// A voice that is gone isn't replaced by another.
	for id, name := range map[string]string{
		"rhvoice/Letícia-F123": "Letícia-F123", "com.apple.voice.compact.pt-BR.Luciana": "Luciana",
		"TTS_MS_PT-BR_MARIA_11.0": "Microsoft Maria", "x\ny": "x y",
	} {
		if _, err := choose(cs, say("en", id), none); err == nil || err.Error() != "the voice “"+name+"” isn't installed" {
			t.Errorf("%s: %v", id, err)
		}
	}
	var ids []string
	for _, v := range listed(append(cs, cs[0])) {
		ids = append(ids, v.ID)
	}
	if want := []string{"us", "gb", "us-poor", "br-poor", "pt-fine"}; !slices.Equal(ids, want) {
		t.Errorf("listed %v, want %v", ids, want)
	}
}

func rows(lines ...string) []speechdVoice {
	var out []speechdVoice
	for _, l := range lines {
		if v, ok := parseSpeechdVoice(strings.ReplaceAll(l, "|", "\t")); ok && !v.altered() {
			out = append(out, v)
		}
	}
	return out
}

func defaults(t *testing.T, cs []candidate) (en, pt string) {
	t.Helper()
	for lang, to := range map[string]*string{"en": &en, "pt": &pt} {
		v, err := choose(cs, say(lang, ""), errNoVoices("none"))
		if err == nil {
			*to = v.ID
		}
	}
	return en, pt
}

func TestSpeechdVoices(t *testing.T) {
	espeak := speechdListing{"espeak-ng", rows("English (Great Britain)|en-GB|none", "English (America)|en-US|none",
		"English (America)+Adam|en-US|Adam", "Portuguese (Portugal)|pt|none", "Portuguese (Brazil)|pt-BR|none", "German|de|none")}
	rhvoice := speechdListing{"rhvoice", rows("Letícia-F123|pt|none")}
	mary := speechdListing{"mary-generic", rows("dfki-spike|en_GB|MALE1", "cmu-slt|en_US|FEMALE1", "pavoque|de|MALE1")}

	cs, hidden := speechdVoices([]speechdListing{espeak, mary, rhvoice}, "espeak-ng")
	if len(cs) != 5 || hidden != 2 {
		t.Fatalf("%d voices, %d hidden: %+v", len(cs), hidden, cs)
	}
	if en, pt := defaults(t, cs); en != "espeak-ng/English (America)" || pt != "rhvoice/Letícia-F123" {
		t.Errorf("defaults %q and %q", en, pt)
	}
	for _, c := range cs {
		if want := map[string]string{"Letícia-F123": "pt-BR", "Portuguese (Portugal)": "pt-PT"}[c.Name]; want != "" && c.Lang != want {
			t.Errorf("%s is %s, want %s", c.Name, c.Lang, want)
		}
	}
	for _, name := range []string{"espeak-ng-mbrola-generic", "Espeak-NG", "rhvoice2", "piper", "openai", "voxin", ""} {
		if cs, hidden := speechdVoices([]speechdListing{{name, rhvoice.rows}}, name); len(cs) != 0 || hidden != 1 {
			t.Errorf("module %q was let in", name)
		}
	}

	// RHVoice has crashed: speech-dispatcher answers for it with another module's voices.
	cs, _ = speechdVoices([]speechdListing{{"rhvoice", espeak.rows}, espeak}, "espeak-ng")
	if en, pt := defaults(t, cs); en != "espeak-ng/English (America)" || pt != "espeak-ng/Portuguese (Brazil)" {
		t.Errorf("a crashed module still speaks: %q and %q", en, pt)
	}
	if cs, hidden = speechdVoices([]speechdListing{{"rhvoice", mary.rows}, mary}, "mary-generic"); len(cs) != 0 || hidden != 2 {
		t.Errorf("text would reach an unknown module: %+v, %d hidden", cs, hidden)
	}
	// Asked in two ways, the two lists differ in length.
	if cs, _ = speechdVoices([]speechdListing{{"espeak-ng", mary.rows[:1]}, mary}, ""); len(cs) != 0 {
		t.Errorf("text would reach an unknown module: %+v", cs)
	}
	if cs, _ = speechdVoices([]speechdListing{{"espeak", espeak.rows}, espeak}, ""); len(cs) != 4 {
		t.Errorf("the old eSpeak hid the new one: %+v", cs)
	}
	if got := rows("a\x01|en|none", "|en|none", "nolang"); len(got) != 0 {
		t.Errorf("odd rows were read: %+v", got)
	}
}

func TestSpeechdScales(t *testing.T) {
	for module, want := range map[string][5]int{ // at 50, 75, 100, 150 and 200 percent
		"espeak-ng": {-100, -50, 0, 25, 50},
		"rhvoice":   {-100, -50, 0, 50, 100},
		"flite":     {-50, -17, 0, 58, 88},
		"pico":      {-63, -31, 0, 13, 25},
		"festival":  {-100, -42, 0, 58, 100},
	} {
		if _, ok := speechdModules[module]; !ok {
			t.Errorf("%s isn't a module", module)
		}
		for i, speed := range []int{50, 75, 100, 150, 200} {
			if got := speechdRate(module, speed); got != want[i] {
				t.Errorf("%s at %d%%: %d, want %d", module, speed, got, want[i])
			}
		}
	}
	for v, want := range map[int]int{1: -98, 50: 0, 80: 60, 100: 100} {
		if got := speechdVolume(v); got != want {
			t.Errorf("volume %d: %d, want %d", v, got, want)
		}
	}
	for in, want := range map[string]string{".": "..", "..": "...", "a.b": "a.b", "<b>": "<b>"} {
		if got := speechdText("rhvoice", in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if got := speechdText("pico", "<speed level='500'>x"); strings.ContainsAny(got, "<>") {
		t.Errorf("Pico got a tag: %q", got)
	}
	u := speech.Utterance{Speed: 900, Volume: 0}
	if speedOf(u) != 200 || volumeOf(u) != 1 {
		t.Error("settings out of range were taken")
	}
}

func TestSpeechdSocket(t *testing.T) {
	const byDefault = "/run/user/1/speech-dispatcher/speechd.sock"
	for address, want := range map[string]string{
		"": byDefault, "unix_socket": byDefault, "unix_socket:": byDefault, "unix_socket:/a:b/s": "/a:b/s",
		"inet_socket:127.0.0.1:6560": byDefault, "inet_socket": byDefault, "/a/s": byDefault,
		"unix_socket:@abstract": byDefault, "unix_socket:rel/s": byDefault,
		"unix_socket:/" + strings.Repeat("a", 200): byDefault,
	} {
		if got := speechdSocket(address, "/run/user/1"); got != want {
			t.Errorf("%q: got %q", address, got)
		}
	}
}

func TestWindowsEngine(t *testing.T) {
	const dir = `C:\Windows\system32`
	for path, want := range map[string]bool{
		`C:\Windows\System32\Speech\Engines\TTS\MSTTSEngine.dll`:                   true,
		`"c:/windows/system32/speech_onecore/engines/tts/MSTTSEngine_OneCore.dll"`: true,
		`C:\Program Files\NaturalVoiceSAPIAdapter\x64\Adapter.dll`:                 false,
		`C:\Windows\System32\Speech\Engines\..\..\evil.dll`:                        false,
		`C:\Windows\System32\Speech\Engines\. .\evil.dll`:                          false,
		`C:\Windows\System32\Speech\Engines\a.txt:evil.dll`:                        false,
		`C:\Windows\System32\Speech\EnginesX\evil.dll`:                             false,
		`C:\Windows\System32x\Speech\Engines\evil.dll`:                             false,
		`C:\Windows\System32\evil.dll`:                                             false,
		`D:\Windows\System32\Speech\Engines\TTS\MSTTSEngine.dll`:                   false,
		`%SystemRoot%\System32\Speech\Engines\TTS\MSTTSEngine.dll`:                 false,
		`\\server\c\Windows\System32\Speech\Engines\x.dll`:                         false,
		`MSTTSEngine.dll`: false, ``: false,
	} {
		if got := windowsEngine(path, dir); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	if windowsEngine(`\speech\engines\x.dll`, "") {
		t.Error("an unknown system folder let an engine in")
	}
}

func TestSAPIVoices(t *testing.T) {
	const dir, desktop, oneCore = `C:\Windows\system32`, `C:\Windows\System32\Speech\Engines\TTS\MSTTSEngine.dll`,
		`C:\Windows\System32\Speech_OneCore\Engines\TTS\MSTTSEngine_OneCore.dll`
	const list = `HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Speech\Voices\Tokens\`
	cs, hidden := sapiVoices([]sapiToken{
		{list + "TTS_MS_EN-US_ZIRA_11.0", "Microsoft Zira Desktop - English (United States)", "409", desktop, false},
		{list + "TTS_MS_PT-BR_MARIA_11.0", "Microsoft Maria Desktop - Portuguese(Brazil)", "416", desktop, false},
		{list + "MSTTS_V110_ptBR_MariaM", "Microsoft Maria - Portuguese (Brazil)", "416", oneCore, true},
		{list + "MSTTS_V110_ptBR_DanielM", "Microsoft Daniel - Portuguese (Brazil)", "416", oneCore, true},
		{list + "Edge-Francisca", "Microsoft Francisca Online (Natural)", "416", `C:\Adapter\a.dll`, false},
		{list + "NoEngine", "Microsoft Ghost", "409;9", "", false},
		{list + "TTS_MS_DE-DE_HEDDA_11.0", "Microsoft Hedda Desktop", "407", desktop, false},
	}, dir)
	if hidden != 2 {
		t.Errorf("%d hidden, want 2", hidden)
	}
	var got []string
	for _, v := range listed(cs) {
		got = append(got, v.ID+"="+v.Name+"="+v.Lang)
	}
	want := []string{"TTS_MS_EN-US_ZIRA_11.0=Microsoft Zira=en-US", "TTS_MS_PT-BR_MARIA_11.0=Microsoft Maria=pt-BR",
		"MSTTS_V110_ptBR_DanielM=Microsoft Daniel=pt-BR"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	for in, want := range map[string]string{"409;9": "en-US", "816": "pt-PT", "9": "en", "2009": "en", "407": "", "": "", "zz": "", "10409": ""} {
		if got := sapiLang(in); got != want {
			t.Errorf("language %q: %q", in, got)
		}
	}
	for speed, want := range map[int]int{50: -6, 100: 0, 150: 4, 200: 6} {
		if got := sapiRate(speed); got != want {
			t.Errorf("speed %d: %d, want %d", speed, got, want)
		}
	}
}

func TestAppleVoices(t *testing.T) {
	cs, hidden := appleVoices(strings.ReplaceAll(`com.apple.speech.synthesis.voice.Bells|Bells|en-US|1|1
com.apple.eloquence.en-US.Eddy|Eddy|en-US|1|0
com.apple.speech.synthesis.voice.Fred|Fred|en-US|1|0
com.apple.voice.compact.en-US.Samantha|Samantha|en-US|1|0
com.apple.voice.premium.pt-PT.Joana|Joana|pt-PT|3|0
com.apple.voice.compact.pt-BR.Luciana|Luciana|pt-BR|1|0
com.apple.voice.compact.de-DE.Anna|Anna|de-DE|1|0
com.acme.cloud.en-US.Eve|Eve|en-US|3|0
com.apple.speech.personalvoice.1|Me|en-US|1|2
com.apple.odd|Odd|en-US|1|what
broken line
`, "|", "\t"))
	if len(cs) != 6 || hidden != 3 {
		t.Fatalf("%d voices, %d hidden: %+v", len(cs), hidden, cs)
	}
	if en, pt := defaults(t, cs); en != "com.apple.voice.compact.en-US.Samantha" || pt != "com.apple.voice.compact.pt-BR.Luciana" {
		t.Errorf("defaults %q and %q", en, pt)
	}
	if l := listed(cs); l[4].Name != "Bells" && l[3].Name != "Bells" {
		t.Errorf("a novelty isn't last: %+v", l)
	}
	for speed, want := range map[int]float32{50: 0.25, 100: 0.5, 200: 0.75} {
		if got := appleRate(speed); got != want {
			t.Errorf("speed %d: %v, want %v", speed, got, want)
		}
	}
}
