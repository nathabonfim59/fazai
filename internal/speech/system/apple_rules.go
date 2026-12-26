package system

import (
	"strconv"
	"strings"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// applePrefix starts the identifiers of the voices that come with macOS or from its settings.
// Other apps' voices have their own.
const applePrefix = "com.apple."

// Traits of a voice, as fz_voice_list writes them.
const (
	appleNovelty  = 1 // bells and singing robots
	applePersonal = 2 // a copy of someone's own voice
)

// appleVoices reads the lines of fz_voice_list: identifier, name, language, quality from 1 to 3,
// and traits, separated by tabs.
func appleVoices(list string) (cs []candidate, hidden int) {
	for line := range strings.Lines(list) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(f) != 5 {
			continue
		}
		lang := bcp47(f[2])
		if !spoken(lang) {
			continue
		}
		quality, _ := strconv.Atoi(f[3])
		traits, err := strconv.Atoi(f[4])
		if !strings.HasPrefix(f[0], applePrefix) || err != nil || traits&applePersonal != 0 {
			hidden++
			continue
		}
		c := candidate{Voice: speech.Voice{ID: f[0], Name: plainText(f[1]), Lang: lang}}
		// Premium, enhanced, then the small ones. Eloquence is a screen reader's voice of the
		// eighties, and the novelties are no choice for anyone who didn't make it.
		c.grade = 3 - min(max(quality, 1), 3)
		switch {
		case traits&appleNovelty != 0:
			c.grade = 5
		case strings.HasPrefix(f[0], applePrefix+"eloquence."):
			c.grade = 4
		case strings.HasPrefix(f[0], applePrefix+"speech.synthesis."):
			c.grade = 3
		}
		cs = append(cs, c)
	}
	return cs, hidden
}

// appleRate is an utterance's rate: 0 to 1, with 0.5 as the normal speed. Apple gives no scale.
// The upper half is known to be much faster than twice the normal speed, so 200 percent stays in
// the middle of it. Not timed on a Mac.
func appleRate(speed int) float32 {
	if speed <= 100 {
		return float32(speed) / 200
	}
	return 0.5 + float32(speed-100)/400
}
