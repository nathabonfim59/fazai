package system

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/speech"
)

// candidate is a voice that may be used, with what the choice of a default needs to know.
type candidate struct {
	speech.Voice
	grade int // how good its kind sounds; lower is better
}

// errNoVoices is a system with no voice fazai may use, in any language it speaks. Each player says
// what to install.
type errNoVoices string

func (e errNoVoices) Error() string { return string(e) }

// choose returns the voice for u: the one it names, else the best one for its language.
func choose(cs []candidate, u speech.Utterance, none error) (speech.Voice, error) {
	if len(cs) == 0 {
		return speech.Voice{}, none
	}
	if u.Voice != "" {
		for _, c := range cs {
			if c.ID == u.Voice {
				return c.Voice, nil
			}
		}
		return speech.Voice{}, fmt.Errorf("the voice “%s” isn't installed", nameOfID(u.Voice))
	}
	best := -1
	for i, c := range cs {
		if language(c.Lang) == language(u.Lang) && (best < 0 || compare(c, cs[best]) < 0) {
			best = i
		}
	}
	if best < 0 {
		return speech.Voice{}, speech.ErrNoVoice
	}
	return cs[best].Voice, nil
}

// compare orders voices of one language, best first. European Portuguese comes after any Brazilian
// voice, however good it is: fazai's Portuguese is Brazilian.
func compare(a, b candidate) int {
	return cmp.Or(
		cmp.Compare(foreign(a.Lang), foreign(b.Lang)),
		cmp.Compare(a.grade, b.grade),
		cmp.Compare(region(a.Lang), region(b.Lang)),
		cmp.Compare(a.Name, b.Name),
		cmp.Compare(a.ID, b.ID),
	)
}

func foreign(lang string) int {
	if language(lang) == "pt" && lang != "pt-BR" && lang != "pt" {
		return 1
	}
	return 0
}

func region(lang string) int {
	switch lang {
	case "pt-BR", "en-US":
		return 0
	case "en-GB", "pt":
		return 1
	case "en":
		return 2
	}
	return 3
}

// listed is what Voices returns: by language, the best first, each ID once.
func listed(cs []candidate) []speech.Voice {
	cs = slices.Clone(cs)
	slices.SortStableFunc(cs, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(language(a.Lang), language(b.Lang)), compare(a, b))
	})
	out := make([]speech.Voice, 0, len(cs))
	seen := map[string]bool{}
	for _, c := range cs {
		if !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c.Voice)
		}
	}
	return out
}

// language is the first part of a BCP 47 tag.
func language(tag string) string {
	l, _, _ := strings.Cut(tag, "-")
	return strings.ToLower(l)
}

// spoken reports whether fazai speaks the language of tag.
func spoken(tag string) bool { l := language(tag); return l == "en" || l == "pt" }

// bcp47 writes a language tag the usual way; systems use "en_GB", "en-gb" and "en-GB-SCOTLAND".
func bcp47(tag string) string {
	parts := strings.Split(strings.ReplaceAll(tag, "_", "-"), "-")
	private := false
	for i, p := range parts {
		p = strings.ToLower(p)
		switch {
		case i == 0 || private:
		case len(p) == 1:
			private = true
		case len(p) == 2:
			p = strings.ToUpper(p)
		case len(p) == 4 && p[0] >= 'a':
			p = strings.ToUpper(p[:1]) + p[1:]
		}
		parts[i] = p
	}
	return strings.Join(parts, "-")
}

// nameOfID is what to call a voice that is gone, of which only the ID is left: "rhvoice/Letícia",
// "TTS_MS_PT-BR_MARIA_11.0" or "com.apple.voice.compact.pt-BR.Luciana".
func nameOfID(id string) string {
	id = plainText(id)
	if _, name, ok := strings.Cut(id, "/"); ok {
		return name
	}
	if strings.HasPrefix(id, applePrefix) {
		return id[strings.LastIndexByte(id, '.')+1:]
	}
	if f := strings.Split(id, "_"); len(f) == 5 && f[0] == "TTS" && f[3] != "" {
		return "Microsoft " + f[3][:1] + strings.ToLower(f[3][1:])
	}
	return id
}

// maxText bounds a line, which is a sentence or less.
const maxText = 2000

// plainText makes s one line of words. Control characters could end a line of the protocol, or be
// commands to a synthesizer; invisible ones have no sound. "[[" starts a command to some of
// Apple's voices and phonemes in eSpeak, and is broken up so that text stays text.
func plainText(s string) string {
	var b strings.Builder
	n := 0
	space := true // drops leading spaces
	last := rune(0)
	for _, r := range s {
		if n >= maxText {
			break
		}
		switch {
		case r == utf8.RuneError || unicode.In(r, unicode.Cf, unicode.Co, unicode.Cs):
			continue
		case unicode.IsControl(r) || unicode.IsSpace(r):
			if !space {
				b.WriteByte(' ')
				n++
			}
			space, last = true, ' '
			continue
		case r == '[' && last == '[':
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		n++
		space, last = false, r
	}
	return strings.TrimRight(b.String(), " ")
}

// percent keeps a setting in the range the contract gives it.
func percent(v, low, high int) int { return min(max(v, low), high) }

func speedOf(u speech.Utterance) int  { return percent(u.Speed, 50, 200) }
func volumeOf(u speech.Utterance) int { return percent(u.Volume, 1, 100) }

// longest is a time no line needs, at half speed and with a slow voice.
func longest(text string) time.Duration {
	return 30*time.Second + time.Duration(utf8.RuneCountInString(text))*300*time.Millisecond
}
