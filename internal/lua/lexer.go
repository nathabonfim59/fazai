package lua

import (
	"fmt"
	"strings"
)

type tokKind uint8

const (
	tEOF tokKind = iota
	tName
	tString
	tNumber
	tKeyword
	tOp
)

type token struct {
	kind tokKind
	text string // name, keyword or operator; the source text of strings and numbers
	val  Value  // tString and tNumber
	line int
}

var keywords = map[string]bool{
	"and": true, "break": true, "do": true, "else": true, "elseif": true, "end": true,
	"false": true, "for": true, "function": true, "goto": true, "if": true, "in": true,
	"local": true, "nil": true, "not": true, "or": true, "repeat": true, "return": true,
	"then": true, "true": true, "until": true, "while": true,
}

// lexer splits source text into tokens. Errors stay in err.
type lexer struct {
	chunk string
	src   string
	pos   int
	line  int
	err   *Error
}

func newLexer(chunk, src string) *lexer {
	l := &lexer{chunk: chunk, src: src, line: 1}
	if strings.HasPrefix(src, "#!") {
		for l.pos < len(src) && src[l.pos] != '\n' {
			l.pos++
		}
	}
	return l
}

// fail records the first error; from then on every token is the end of file.
func (l *lexer) fail(line int, format string, args ...any) {
	if l.err == nil {
		l.err = &Error{Value: fmt.Sprintf("%s:%d: %s", l.chunk, line, fmt.Sprintf(format, args...))}
	}
	l.pos = len(l.src)
}

func (l *lexer) peek(n int) byte {
	if l.pos+n < len(l.src) {
		return l.src[l.pos+n]
	}
	return 0
}

func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' }
func isAlnum(c byte) bool { return isAlpha(c) || isDigit(c) }

// newline skips one line end, counting \r\n and \n\r as one.
func (l *lexer) newline() {
	c := l.src[l.pos]
	l.pos++
	if n := l.peek(0); (n == '\n' || n == '\r') && n != c {
		l.pos++
	}
	l.line++
}

func (l *lexer) next() token {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n' || c == '\r':
			l.newline()
		case c == ' ' || c == '\t' || c == '\v' || c == '\f':
			l.pos++
		case c == '-' && l.peek(1) == '-':
			l.comment()
		case isAlpha(c):
			return l.name()
		case isDigit(c) || c == '.' && isDigit(l.peek(1)):
			return l.number()
		case c == '"' || c == '\'':
			return l.quoted()
		case c == '[' && l.longLevel() >= 0:
			line, start := l.line, l.pos
			s, _ := l.longText("string")
			return token{tString, l.src[start:l.pos], s, line}
		default:
			return l.operator()
		}
	}
	return token{kind: tEOF, text: "<eof>", line: l.line}
}

func (l *lexer) comment() {
	l.pos += 2
	if l.peek(0) == '[' && l.longLevel() >= 0 {
		l.longText("comment")
		return
	}
	for l.pos < len(l.src) && l.src[l.pos] != '\n' && l.src[l.pos] != '\r' {
		l.pos++
	}
}

func (l *lexer) name() token {
	start := l.pos
	for l.pos < len(l.src) && isAlnum(l.src[l.pos]) {
		l.pos++
	}
	s := l.src[start:l.pos]
	kind := tName
	if keywords[s] {
		kind = tKeyword
	}
	return token{kind: kind, text: s, line: l.line}
}

func (l *lexer) number() token {
	start := l.pos
	exp := byte('e')
	if l.src[l.pos] == '0' && l.peek(1)|0x20 == 'x' {
		exp = 'p'
		l.pos += 2
	}
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c|0x20 == exp {
			l.pos++
			if n := l.peek(0); n == '-' || n == '+' {
				l.pos++
			}
			continue
		}
		if _, ok := hexDigit(c); !ok && c != '.' {
			break
		}
		l.pos++
	}
	if l.pos < len(l.src) && isAlpha(l.src[l.pos]) {
		l.pos++ // makes it malformed
	}
	s := l.src[start:l.pos]
	v, ok := parseNumber(s)
	if !ok {
		l.fail(l.line, "malformed number near '%s'", clip(s, 80))
	}
	return token{tNumber, s, v, l.line}
}

// longLevel returns the number of = in a long bracket, or -1 if it isn't one.
func (l *lexer) longLevel() int {
	n := 0
	for l.peek(1+n) == '=' {
		n++
	}
	if l.peek(1+n) == '[' {
		return n
	}
	return -1
}

func (l *lexer) longText(what string) (string, bool) {
	level, start := l.longLevel(), l.line
	l.pos += level + 2
	if c := l.peek(0); l.pos < len(l.src) && (c == '\n' || c == '\r') {
		l.newline()
	}
	closing := "]" + strings.Repeat("=", level) + "]"
	var b strings.Builder
	from := l.pos
	for l.pos < len(l.src) {
		switch c := l.src[l.pos]; {
		case c == ']' && strings.HasPrefix(l.src[l.pos:], closing):
			b.WriteString(l.src[from:l.pos])
			l.pos += len(closing)
			return b.String(), true
		case c == '\n' || c == '\r':
			b.WriteString(l.src[from:l.pos])
			b.WriteByte('\n')
			l.newline()
			from = l.pos
		default:
			l.pos++
		}
	}
	l.fail(l.line, "unfinished long %s (starting at line %d) near <eof>", what, start)
	return "", false
}

func (l *lexer) quoted() token {
	start, line, quote := l.pos, l.line, l.src[l.pos]
	l.pos++
	var b strings.Builder
	from := l.pos
	for {
		if l.pos >= len(l.src) {
			l.fail(l.line, "unfinished string near <eof>")
			return token{kind: tEOF, line: line}
		}
		c := l.src[l.pos]
		switch c {
		case quote:
			b.WriteString(l.src[from:l.pos])
			l.pos++
			return token{tString, l.src[start:l.pos], b.String(), line}
		case '\n', '\r':
			l.fail(l.line, "unfinished string near '%s'", clip(l.src[start:l.pos], 80))
			return token{kind: tEOF, line: line}
		case '\\':
			b.WriteString(l.src[from:l.pos])
			if msg := l.escape(&b); msg != "" {
				end := min(l.pos+1, len(l.src))
				near := l.src[start:end]
				if len(near) > 80 {
					near = near[len(near)-80:]
				}
				l.fail(l.line, "%s near '%s'", msg, near)
				return token{kind: tEOF, line: line}
			}
			from = l.pos
		default:
			l.pos++
		}
	}
}

// escape reads one backslash sequence and returns what is wrong with it. On an
// error pos is left at the offending character.
func (l *lexer) escape(b *strings.Builder) string {
	l.pos++
	c := l.peek(0)
	if simple := strings.IndexByte("abfnrtv\\\"'", c); simple >= 0 && l.pos < len(l.src) {
		b.WriteByte("\a\b\f\n\r\t\v\\\"'"[simple])
		l.pos++
		return ""
	}
	switch {
	case l.pos >= len(l.src):
		return "" // the caller reports the unfinished string
	case c == '\n' || c == '\r':
		l.newline()
		b.WriteByte('\n')
	case c == 'z':
		l.pos++
		for l.pos < len(l.src) && strings.IndexByte(spaces, l.src[l.pos]) >= 0 {
			if n := l.src[l.pos]; n == '\n' || n == '\r' {
				l.newline()
			} else {
				l.pos++
			}
		}
	case c == 'x':
		v := 0
		for range 2 {
			l.pos++
			d, ok := hexDigit(l.peek(0))
			if !ok {
				return "hexadecimal digit expected"
			}
			v = v<<4 | d
		}
		l.pos++
		b.WriteByte(byte(v))
	case c == 'u':
		return l.unicodeEscape(b)
	case isDigit(c):
		v := 0
		for i := 0; i < 3 && isDigit(l.peek(0)); i++ {
			v = v*10 + int(l.src[l.pos]-'0')
			l.pos++
		}
		if v > 255 {
			return "decimal escape too large"
		}
		b.WriteByte(byte(v))
	default:
		return "invalid escape sequence"
	}
	return ""
}

func (l *lexer) unicodeEscape(b *strings.Builder) string {
	l.pos++
	if l.peek(0) != '{' {
		return "missing '{'"
	}
	l.pos++
	v, n := uint64(0), 0
	for ; ; n++ {
		d, ok := hexDigit(l.peek(0))
		if !ok {
			break
		}
		if v = v<<4 | uint64(d); v > 0x7fffffff {
			return "UTF-8 value too large"
		}
		l.pos++
	}
	if n == 0 {
		return "hexadecimal digit expected"
	}
	if l.peek(0) != '}' {
		return "missing '}'"
	}
	l.pos++
	b.Write(appendUTF8(nil, uint32(v)))
	return ""
}

// appendUTF8 encodes up to 31 bits, as Lua does, surrogates included.
func appendUTF8(b []byte, x uint32) []byte {
	if x < 0x80 {
		return append(b, byte(x))
	}
	var buf [6]byte
	n, first := len(buf), uint32(0x3f)
	for {
		n--
		buf[n] = byte(0x80 | x&0x3f)
		x >>= 6
		first >>= 1
		if x <= first {
			break
		}
	}
	n--
	buf[n] = byte(^first<<1 | x)
	return append(b, buf[n:]...)
}

var operators3 = []string{"..."}
var operators2 = []string{"..", "==", "~=", "<=", ">=", "//", "::", "<<", ">>"}

func (l *lexer) operator() token {
	rest := l.src[l.pos:]
	for _, set := range [][]string{operators3, operators2} {
		for _, op := range set {
			if strings.HasPrefix(rest, op) {
				l.pos += len(op)
				return token{kind: tOp, text: op, line: l.line}
			}
		}
	}
	if strings.HasPrefix(rest, "[=") {
		l.fail(l.line, "invalid long string delimiter near '[='")
		return token{kind: tEOF, line: l.line}
	}
	l.pos++
	// Anything else is a token too, which no rule of the parser takes.
	if c := rest[0]; c < ' ' || c >= 0x7f {
		return token{kind: tOp, text: fmt.Sprintf("<\\%d>", c), line: l.line}
	}
	return token{kind: tOp, text: rest[:1], line: l.line}
}
