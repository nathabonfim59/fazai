package system

import (
	"math"
	"strconv"
	"strings"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// sapiToken is one voice of the Windows registry.
type sapiToken struct {
	id      string // its whole registry path, as SAPI takes it
	name    string
	langs   string // LANGIDs in hex: "416", or "409;9"
	engine  string // the DLL that speaks it, with no variables left; "" when unknown
	oneCore bool   // from the newer list, which SAPI's own programs don't show
}

// key is the last part of the token's path. It alone is kept in Settings.
func (t sapiToken) key() string { return t.id[strings.LastIndexByte(t.id, '\\')+1:] }

// windowsSpeechFolders hold Windows' own engines, under the system folder. Only an administrator
// can write there. The vendor a voice names is no proof of anything.
var windowsSpeechFolders = []string{`\speech\engines\`, `\speech_onecore\engines\`}

// windowsEngine reports whether path is an engine of Windows itself.
func windowsEngine(path, systemDir string) bool {
	path = strings.ToLower(strings.ReplaceAll(strings.Trim(strings.TrimSpace(path), `"`), "/", `\`))
	systemDir = strings.ToLower(strings.TrimRight(systemDir, `\`))
	rest, ok := strings.CutPrefix(path, systemDir)
	if !ok || systemDir == "" || !strings.HasSuffix(rest, ".dll") {
		return false
	}
	// "..", a second colon (another stream of a file) and names Windows trims lead elsewhere.
	for _, part := range strings.Split(rest[1:], `\`) {
		if part == "" || strings.ContainsAny(part, `:*?"<>|%~`) || strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	for _, f := range windowsSpeechFolders {
		if strings.HasPrefix(rest, f) {
			return true
		}
	}
	return false
}

// sapiVoices sorts out which voices may be used.
func sapiVoices(ts []sapiToken, systemDir string) (cs []candidate, hidden int) {
	desktop := map[string]bool{}
	for _, t := range ts {
		if !t.oneCore && windowsEngine(t.engine, systemDir) {
			desktop[sapiName(t.name)+sapiLang(t.langs)] = true
		}
	}
	for _, t := range ts {
		lang := sapiLang(t.langs)
		switch {
		case !spoken(lang):
		case !windowsEngine(t.engine, systemDir):
			hidden++
		case t.oneCore && desktop[sapiName(t.name)+lang]:
			// The same voice twice: the desktop one is made for SAPI.
		default:
			c := candidate{Voice: speech.Voice{ID: t.key(), Name: sapiName(t.name), Lang: lang}}
			if t.oneCore {
				c.grade = 1
			}
			cs = append(cs, c)
		}
	}
	return cs, hidden
}

// sapiName shortens "Microsoft Maria Desktop - Portuguese(Brazil)", whose language is shown beside
// it.
func sapiName(name string) string {
	name, _, _ = strings.Cut(plainText(name), " - ")
	return strings.TrimSuffix(name, " Desktop")
}

// sapiRegions are the sublanguages of English (9) and Portuguese (22).
var sapiRegions = map[uint64]string{
	0x0409: "en-US", 0x0809: "en-GB", 0x0c09: "en-AU", 0x1009: "en-CA", 0x1409: "en-NZ", 0x1809: "en-IE",
	0x1c09: "en-ZA", 0x4009: "en-IN", 0x0416: "pt-BR", 0x0816: "pt-PT",
}

// sapiLang reads a token's Language, or returns "" for one fazai doesn't speak.
func sapiLang(langs string) string {
	first, _, _ := strings.Cut(langs, ";")
	id, err := strconv.ParseUint(strings.TrimSpace(first), 16, 16)
	if err != nil {
		return ""
	}
	if l := sapiRegions[id]; l != "" {
		return l
	}
	switch id & 0x3ff { // the primary language
	case 0x09:
		return "en"
	case 0x16:
		return "pt"
	}
	return ""
}

// sapiRate is SetRate's scale, -10 to 10. Each end is three times slower or faster.
func sapiRate(speed int) int {
	return int(math.Round(10 * math.Log(float64(speed)/100) / math.Log(3)))
}
