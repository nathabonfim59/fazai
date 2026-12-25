package system

import (
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// speechdModules are the synthesizers of speech-dispatcher that work on this computer only, with
// how good they sound (lower is better). A module of any other name may be sd_generic, which runs
// whatever command its configuration says.
var speechdModules = map[string]int{"rhvoice": 0, "pico": 1, "espeak-ng": 2, "flite": 3, "festival": 4}

// speechdVoice is one row of LIST SYNTHESIS_VOICES.
type speechdVoice struct{ name, lang, variant string }

func parseSpeechdVoice(row string) (speechdVoice, bool) {
	f := strings.Split(row, "\t")
	if len(f) < 2 || f[0] == "" || len(row) > 400 || plainText(f[0]) != f[0] {
		return speechdVoice{}, false
	}
	v := speechdVoice{name: f[0], lang: bcp47(f[1])}
	if len(f) > 2 {
		v.variant = f[2]
	}
	return v, true
}

// altered reports a voice that is another one with an effect: eSpeak has a hundred per language.
func (v speechdVoice) altered() bool {
	return v.variant != "" && v.variant != "none" && strings.HasSuffix(v.name, "+"+v.variant)
}

// speechdLang is the language of a module's voice. Both of these say plain "pt": RHVoice's
// Portuguese is Brazilian, eSpeak's is European.
func speechdLang(module, lang string) string {
	switch {
	case lang == "pt" && module == "rhvoice":
		return "pt-BR"
	case lang == "pt" && module == "espeak-ng":
		return "pt-PT"
	}
	return lang
}

// speechdListing is what each output module answered to the same questions.
type speechdListing struct {
	module string
	rows   []speechdVoice
}

// speechdVoices sorts out which voices may be used. A module that has crashed stays in
// speech-dispatcher's list, but its lines, and questions about it, silently go to another module:
// the default one, or else the first that works. Two modules with the same voices show that, and
// which of them is real can't be told. So one that has only voices of a module that isn't allowed is
// left out, since its lines could reach that one. The rows are without altered voices.
func speechdVoices(all []speechdListing, byDefault string) (cs []candidate, hidden int) {
	for _, l := range all {
		grade, allowed := speechdModules[l.module]
		twin := slices.ContainsFunc(all, func(o speechdListing) bool {
			if o.module == l.module || len(l.rows) == 0 || slices.ContainsFunc(l.rows, func(v speechdVoice) bool {
				return !slices.Contains(o.rows, v)
			}) {
				return false
			}
			_, fine := speechdModules[o.module]
			// The old eSpeak is as local as its successor, and has the same voices when it is a
			// link to it.
			return !fine && o.module != "espeak" || fine && o.module == byDefault
		})
		for _, v := range l.rows {
			if !spoken(v.lang) {
				continue
			}
			switch {
			case !allowed:
				hidden++
			case !twin:
				cs = append(cs, candidate{Voice: speech.Voice{
					ID: l.module + "/" + v.name, Name: v.name, Lang: speechdLang(l.module, v.lang),
				}, grade: grade})
			}
		}
	}
	return cs, hidden
}

// speechdRate is the RATE, from -100 to 100, at which module speaks at speed percent. Each module
// has its own scale: eSpeak, RHVoice and Festival double their speed at 50, 100 and 100.
// eSpeak and RHVoice were timed; the others follow their source.
func speechdRate(module string, speed int) int {
	s := float64(speed)
	var r float64
	switch module {
	case "flite": // stretches by 1-rate/175 above zero, 1-rate/50 below
		if r = 175 * (1 - 100/s); speed < 100 {
			r = 50 * (1 - 100/s)
		}
	case "pico": // 20 to 100 to 500 percent
		if r = (s - 100) / 4; speed < 100 {
			r = (s - 100) / 0.8
		}
	case "festival": // two to the power of rate/100
		r = 100 * math.Log2(s/100)
	case "rhvoice":
		if r = s - 100; speed < 100 {
			r *= 2
		}
	default:
		if r = (s - 100) / 2; speed < 100 {
			r = 2 * (s - 100)
		}
	}
	return min(max(int(math.Round(r)), -100), 100)
}

// speechdVolume is the VOLUME, from -100 to 100. 100 is what speech-dispatcher uses by itself.
func speechdVolume(volume int) int { return 2*volume - 100 }

// speechdText is text as the lines of SPEAK carry it. A line that starts with a dot gets one more,
// since a dot alone ends the message. Pico reads tags inside its text, after speech-dispatcher
// has undone its own escaping, so it gets none.
func speechdText(module, text string) string {
	if module == "pico" {
		text = strings.NewReplacer("<", " ", ">", " ").Replace(text)
	}
	if strings.HasPrefix(text, ".") {
		text = "." + text
	}
	return text
}

// maxSocketPath is what fits a Unix socket address.
const maxSocketPath = 107

// speechdSocket is where speech-dispatcher listens: what SPEECHD_ADDRESS says if that is a Unix
// socket, else its default. A network address is ignored, for the text would leave in the clear.
func speechdSocket(address, runtimeDir string) string {
	if path, ok := strings.CutPrefix(address, "unix_socket:"); ok && filepath.IsAbs(path) && len(path) <= maxSocketPath {
		return path
	}
	return filepath.Join(runtimeDir, "speech-dispatcher", "speechd.sock")
}
