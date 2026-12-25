package plugin

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// cleanLine makes s safe to show on one line: no control characters, no invisible or
// direction-changing ones (they could make an approval read differently from what runs), and at
// most max characters.
func cleanLine(s string, max int) string {
	return clip(strings.Join(strings.Fields(cleanRunes(s, false)), " "), max)
}

// cleanBlock is cleanLine for text of several lines.
func cleanBlock(s string, max int) string {
	return clip(strings.TrimSpace(cleanRunes(s, true)), max)
}

// Printable is s without anything a terminal would act on.
func Printable(s string) string { return cleanRunes(s, true) }

func cleanRunes(s string, lines bool) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case (r == '\n' || r == '\t') && lines:
			return r
		case r == '\t' || r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029':
			return ' '
		case unicode.IsControl(r):
			return '\uFFFD'
		case unicode.Is(unicode.Cf, r) && r != '\u200d' && r != '\u200c':
			return -1 // bidi overrides, zero-width spaces, soft hyphens
		}
		return r
	}, s)
}

// clip shortens s to max characters and says how many are missing, so nothing is hidden silently.
func clip(s string, max int) string {
	n := utf8.RuneCountInString(s)
	if n <= max {
		return s
	}
	i := 0
	for at := range s {
		if i == max {
			return s[:at] + fmt.Sprintf("… (%d more characters)", n-max)
		}
		i++
	}
	return s
}

// clipBytes shortens s to max bytes at a character boundary, with a note for the reader in them.
func clipBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max - 48
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n[%d more bytes left out]", len(s)-cut)
}
