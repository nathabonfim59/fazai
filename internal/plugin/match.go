package plugin

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxPatternLen   = 200 // bytes of one phrase
	maxPatternWords = 32
	maxRequestLen   = 4 << 10 // a longer request is never a phrase
	maxRequestWords = 200
)

// Phrases are compared word by word on a folded copy (lower case, no accents, no punctuation),
// while captures are cut from the text itself, so they keep what the user said.

// word is one word of a request: its folded form and where it is in the text.
type word struct {
	fold       string
	start, end int
}

// token is one part of a pattern: a folded word, or a capture.
type token struct {
	word    string
	capture string
}

// pattern is a compiled phrase.
type pattern struct {
	src      string
	tokens   []token
	captures int
}

var captureName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,31}$`)

func parsePattern(src string) (pattern, error) {
	p := pattern{src: strings.TrimSpace(src)}
	if len(src) > maxPatternLen || !plainText(p.src) {
		return p, fmt.Errorf("the phrase %q is too long or has characters that can't be shown", clip(src, 40))
	}
	seen := map[string]bool{}
	rest := p.src
	literal := false
	for rest != "" {
		before, after, open := strings.Cut(rest, "{")
		if strings.Contains(before, "}") {
			return p, fmt.Errorf("the phrase %q has a } without a {", p.src)
		}
		for _, w := range splitWords(before) {
			p.tokens = append(p.tokens, token{word: w.fold})
			literal = true
		}
		if !open {
			break
		}
		name, tail, closed := strings.Cut(after, "}")
		switch {
		case !closed:
			return p, fmt.Errorf("the phrase %q has a { without a }", p.src)
		case !captureName.MatchString(name):
			return p, fmt.Errorf("the phrase %q: {%s} must be a name of letters, digits and _", p.src, clip(name, 40))
		case seen[name]:
			return p, fmt.Errorf("the phrase %q has {%s} twice", p.src, name)
		case len(p.tokens) > 0 && p.tokens[len(p.tokens)-1].capture != "":
			return p, fmt.Errorf("the phrase %q needs a word between {%s} and the one before it", p.src, name)
		}
		seen[name] = true
		p.captures++
		p.tokens = append(p.tokens, token{capture: name})
		rest = tail
	}
	if !literal {
		return p, fmt.Errorf("the phrase %q needs at least one word outside {…}, or it would take every request", p.src)
	}
	if len(p.tokens) > maxPatternWords {
		return p, fmt.Errorf("the phrase %q has more than %d words", clip(p.src, 40), maxPatternWords)
	}
	return p, nil
}

// match reports whether the whole request fits p, and the captures. When more than one split is
// possible the first capture takes as few words as it can, then the next one. The table makes the
// work pattern × request words whatever they are.
func (p *pattern) match(text string, words []word) (map[string]string, bool) {
	n, m := len(p.tokens), len(words)
	if m < n || p.captures == 0 && m != n {
		return nil, false
	}
	if p.captures == 0 {
		for i, t := range p.tokens {
			if t.word != words[i].fold {
				return nil, false
			}
		}
		return nil, true
	}
	if t := p.tokens[0]; t.capture == "" && t.word != words[0].fold {
		return nil, false
	}
	// fits[i][j]: tokens from i on can take exactly the words from j on.
	fits := make([][]bool, n+1)
	for i := range fits {
		fits[i] = make([]bool, m+1)
	}
	fits[n][m] = true
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if t := p.tokens[i]; t.capture == "" {
				fits[i][j] = t.word == words[j].fold && fits[i+1][j+1]
			} else {
				fits[i][j] = fits[i+1][j+1] || fits[i][j+1] // end here, or take one more word
			}
		}
	}
	if !fits[0][0] {
		return nil, false
	}
	got := make(map[string]string, p.captures)
	j := 0
	for i, t := range p.tokens {
		if t.capture == "" {
			j++
			continue
		}
		from := j
		for j++; !fits[i+1][j]; j++ {
		}
		got[t.capture] = spanText(text, words, from, j)
	}
	return got, true
}

// spanText is what the user said for words[from:to]: up to the neighbouring words, so "C++" and
// "~/notes" stay whole, without the punctuation of the sentence around them.
func spanText(text string, words []word, from, to int) string {
	start, end := 0, len(text)
	if from > 0 {
		start = words[from-1].end
	}
	if to < len(words) {
		end = words[to].start
	}
	s := strings.TrimLeftFunc(text[start:end], func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",;:!?…\"“”„«»‘’'()[]", r)
	})
	s = strings.TrimRightFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(".,;:!?…\"“”„«»‘’'()[]", r)
	})
	if s == "" {
		s = text[words[from].start:words[to-1].end]
	}
	return s
}

// splitWords cuts text into words: runs of letters and digits. An apostrophe inside a word
// belongs to it ("what's" is "whats"), everything else separates.
func splitWords(text string) []word {
	var out []word
	var cur strings.Builder
	start, end := -1, 0
	flush := func() {
		if start >= 0 && cur.Len() > 0 {
			out = append(out, word{fold: cur.String(), start: start, end: end})
		}
		cur.Reset()
		start = -1
	}
	for i, r := range text {
		switch {
		case r == '~' && standsAlone(text, i): // the home folder, as in "open ~" and "open ~/notes"
			flush()
			out = append(out, word{fold: "~", start: i, end: i + 1})
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mc, r):
			if start < 0 {
				start = i
			}
			cur.WriteString(foldRune(r))
			end = i + utf8.RuneLen(r)
		case unicode.Is(unicode.M, r) || unicode.Is(unicode.Cf, r): // a separate accent
			if start >= 0 {
				end = i + utf8.RuneLen(r)
			}
		case r == '\'' || r == '’' || r == '‘' || r == 'ʼ' || r == '`' || r == '´':
		default:
			flush()
		}
	}
	flush()
	return out
}

// standsAlone reports whether the character at i has no letter, digit or other ~ beside it.
func standsAlone(text string, i int) bool {
	part := func(r rune) bool { return r == '~' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRuneInString(text[:i])
	after, _ := utf8.DecodeRuneInString(text[i+1:])
	return !part(before) && !part(after)
}

// requestWords is splitWords for a request, or an error when it can't be a phrase.
func requestWords(text string) ([]word, error) {
	if len(text) > maxRequestLen || !utf8.ValidString(text) {
		return nil, errors.New("too long")
	}
	w := splitWords(text)
	if len(w) == 0 || len(w) > maxRequestWords {
		return nil, errors.New("not a phrase")
	}
	return w, nil
}

// accents lists the accented Latin letters under their base; the standard library has no Unicode
// decomposition. Letters of other scripts are compared as they are.
var accents = func() map[rune]string {
	m := map[rune]string{}
	for base, letters := range map[string]string{
		"a": "àáâãäåāăąǎǟǡǻȁȃȧạảấầẩẫậắằẳẵặ", "b": "ḃḅḇ", "c": "çćĉċčḉ", "d": "ďđḋḍḏḑḓð",
		"e": "èéêëēĕėęěȅȇȩẹẻẽếềểễệḕḗḙḛḝ", "f": "ḟ", "g": "ĝğġģǧǵḡ", "h": "ĥħȟḣḥḧḩḫ",
		"i": "ìíîïĩīĭįǐȉȋḭḯỉịı", "j": "ĵǰ", "k": "ķǩḱḳḵ", "l": "ĺļľŀłḷḹḻḽ", "m": "ḿṁṃ",
		"n": "ñńņňŉǹṅṇṉṋ", "o": "òóôõöøōŏőơǒǫǭǿȍȏȫȭȯȱọỏốồổỗộớờởỡợṍṏṑṓ", "p": "ṕṗ",
		"r": "ŕŗřȑȓṙṛṝṟ", "s": "śŝşšșṡṣṥṧṩ", "t": "ţťŧțṫṭṯṱẗ",
		"u": "ùúûüũūŭůűųưǔǖǘǚǜȕȗụủứừửữựṳṵṷṹṻ", "v": "ṽṿ", "w": "ŵẁẃẅẇẉẘ", "x": "ẋẍ",
		"y": "ýÿŷȳẏẙỳỵỷỹ", "z": "źżžẑẓẕ", "ss": "ß", "ae": "æǽ", "oe": "œ", "th": "þ",
	} {
		for _, r := range letters {
			m[r] = base
		}
	}
	return m
}()

func foldRune(r rune) string {
	if r < 0x80 {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		return string(r)
	}
	r = unicode.ToLower(r)
	if s, ok := accents[r]; ok {
		return s
	}
	return string(r)
}
