package speech

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxReply is how much of an answer is read aloud, in characters.
const maxReply = 200

var (
	listItem   = regexp.MustCompile(`^(?:[-*+•]|\d+[.)])\s`)
	image      = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	namedLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	inlineCode = regexp.MustCompile("`+[^`]*`+")
	emphasis   = regexp.MustCompile(`\*+|~~|__|\b_|_\b`)
	spaceStop  = regexp.MustCompile(`\s+([.,;:!?])`)
)

// abbreviations end in a full stop that doesn't end the sentence.
var abbreviations = wordSet("e.g. i.e. mr. mrs. ms. dr. dra. sr. sra. st. vs. p. pág. ex. no. approx.")

// replyText is what is read of an answer: its first sentence, without code, links, lists, tables
// and anything that looks private. "" when nothing is left worth hearing.
func replyText(md string) string {
	for _, p := range paragraphs(md) {
		if secretField.MatchString(p) {
			return "" // without the secret there is no sentence left
		}
		if s := firstSentence(cleanReply(p)); strings.IndexFunc(s, unicode.IsLetter) >= 0 {
			return shortenTitle(s, maxReply)
		}
	}
	return ""
}

// paragraphs are the parts of md that are plain prose.
func paragraphs(md string) []string {
	var out []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
			cur = nil
		}
	}
	fence := ""
	inList := false // a list's items can go on for several lines
	for raw := range strings.Lines(md) {
		s := strings.TrimSpace(raw)
		if fence != "" {
			if strings.HasPrefix(s, fence) {
				fence = ""
			}
			continue
		}
		switch {
		case strings.HasPrefix(s, "```"), strings.HasPrefix(s, "~~~"):
			fence = s[:3]
			flush()
		case s == "":
			flush()
			inList = false
		case listItem.MatchString(s):
			flush()
			inList = true
		case strings.HasPrefix(raw, "    "), strings.HasPrefix(raw, "\t"), // code
			strings.HasPrefix(s, "#"), strings.HasPrefix(s, ">"), strings.HasPrefix(s, "|"), strings.Count(s, "|") > 1:
			flush()
		case inList:
		default:
			cur = append(cur, s)
		}
	}
	flush()
	return out
}

func cleanReply(s string) string {
	s = image.ReplaceAllString(s, "")
	s = namedLink.ReplaceAllString(s, "$1")
	s = inlineCode.ReplaceAllString(s, "")
	s = emphasis.ReplaceAllString(s, "")
	s = cleanWords(plain(s))
	return spaceStop.ReplaceAllString(s, "$1")
}

// firstSentence cuts s after its first sentence. A full stop inside a number, a file name or an
// abbreviation doesn't end one.
func firstSentence(s string) string {
	for i, r := range s {
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		end := i + utf8.RuneLen(r)
		rest := strings.TrimLeft(s[end:], `.!?)"'”’`)
		if rest != "" && rest[0] != ' ' {
			continue
		}
		if r == '.' && rest != "" {
			word := strings.ToLower(s[strings.LastIndexByte(s[:i], ' ')+1 : end])
			if abbreviations[word] {
				continue
			}
		}
		return s[:len(s)-len(rest)]
	}
	return s
}
