package lua

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unsafe"
)

// spec is one parsed conversion of string.format.
type spec struct {
	text  string // "%5.2f"
	conv  byte
	flags string
	width int
	prec  int // -1 when absent
}

const formatFlags = "-+#0 "

// allowed gives the flags of each conversion, and whether it takes a precision.
var allowed = map[byte]struct {
	flags string
	prec  bool
}{
	'c': {"-", false}, 'p': {"-", false}, 's': {"-", true},
	'd': {"-+0 ", true}, 'i': {"-+0 ", true}, 'u': {"-0", true},
	'o': {"-#0", true}, 'x': {"-#0", true}, 'X': {"-#0", true},
	'a': {formatFlags, true}, 'A': {formatFlags, true}, 'e': {formatFlags, true}, 'E': {formatFlags, true},
	'f': {formatFlags, true}, 'g': {formatFlags, true}, 'G': {formatFlags, true}, 'q': {"", false},
}

func (sp *spec) has(flag byte) bool { return strings.IndexByte(sp.flags, flag) >= 0 }

// parseSpec reads the conversion at the start of f, which begins with '%'.
func parseSpec(f string) (*spec, error) {
	i := 1
	for i < len(f) && (strings.IndexByte(formatFlags+".", f[i]) >= 0 || isDigit(f[i])) {
		i++
	}
	if i > 21 {
		return nil, errf("invalid format (too long)")
	}
	if i == len(f) {
		return nil, errf("invalid conversion '%s' to 'format'", f)
	}
	sp := &spec{text: f[:i+1], conv: f[i], prec: -1}
	rule, ok := allowed[sp.conv]
	if !ok {
		return nil, errf("invalid conversion '%s' to 'format'", sp.text)
	}
	if sp.conv == 'q' {
		if len(sp.text) > 2 {
			return nil, errf("specifier '%%q' cannot have modifiers")
		}
		return sp, nil
	}
	rest := sp.text[1 : len(sp.text)-1]
	body := strings.TrimLeft(rest, rule.flags)
	sp.flags = rest[:len(rest)-len(body)]
	sp.width, body = twoDigits(body)
	if rule.prec && strings.HasPrefix(body, ".") {
		sp.prec, body = twoDigits(body[1:])
	}
	if body != "" || strings.HasPrefix(rest[len(sp.flags):], "0") {
		return nil, errf("invalid conversion specification: '%s'", sp.text)
	}
	return sp, nil
}

func twoDigits(s string) (int, string) {
	n, i := 0, 0
	for i < 2 && i < len(s) && isDigit(s[i]) {
		n = n*10 + int(s[i]-'0')
		i++
	}
	return n, s[i:]
}

func stringFormat(c *Call) ([]Value, error) {
	format, err := c.String(0)
	if err != nil {
		return nil, err
	}
	out := &output{s: c.s}
	defer out.done()
	arg := 0
	for {
		i := strings.IndexByte(format, '%')
		if i < 0 {
			if err := out.add(format); err != nil {
				return nil, err
			}
			break
		}
		if err := out.add(format[:i]); err != nil {
			return nil, err
		}
		format = format[i:]
		if strings.HasPrefix(format, "%%") {
			if err := out.add("%"); err != nil {
				return nil, err
			}
			format = format[2:]
			continue
		}
		arg++
		if arg >= len(c.Args) {
			return nil, c.ArgError(arg, "no value")
		}
		sp, err := parseSpec(format)
		if err != nil {
			return nil, err
		}
		format = format[len(sp.text):]
		text, err := sp.format(c, arg)
		if err != nil {
			return nil, err
		}
		if err := out.add(text); err != nil {
			return nil, err
		}
		if err := c.s.tick(1); err != nil {
			return nil, err
		}
	}
	res, err := out.string()
	return c.ret(res), err
}

func (sp *spec) format(c *Call, arg int) (string, error) {
	switch sp.conv {
	case 'c':
		n, err := c.Int(arg)
		if err != nil {
			return "", err
		}
		return sp.pad("", string([]byte{byte(n)}), false), nil
	case 'd', 'i', 'u', 'o', 'x', 'X':
		n, err := c.Int(arg)
		if err != nil {
			return "", err
		}
		return sp.integer(n), nil
	case 'a', 'A', 'e', 'E', 'f', 'g', 'G':
		f, err := c.Float(arg)
		if err != nil {
			return "", err
		}
		return sp.float(f), nil
	case 'p':
		return sp.pad("", pointer(c.Args[arg]), false), nil
	case 'q':
		return quote(c, arg)
	}
	str, err := c.s.tostring(c.Args[arg])
	if err != nil || len(sp.text) == 2 {
		return str, err
	}
	if strings.IndexByte(str, 0) >= 0 {
		return "", c.ArgError(arg, "string contains zeros")
	}
	if sp.prec >= 0 && sp.prec < len(str) {
		str = str[:sp.prec]
	}
	return sp.pad("", str, false), nil
}

// pad fills up to the width: zeros go between the sign and the digits.
func (sp *spec) pad(sign, body string, zeros bool) string {
	n := sp.width - len(sign) - len(body)
	switch {
	case n <= 0:
		return sign + body
	case sp.has('-'):
		return sign + body + strings.Repeat(" ", n)
	case zeros && sp.has('0'):
		return sign + strings.Repeat("0", n) + body
	}
	return strings.Repeat(" ", n) + sign + body
}

func (sp *spec) sign(neg bool) string {
	switch {
	case neg:
		return "-"
	case sp.has('+'):
		return "+"
	case sp.has(' '):
		return " "
	}
	return ""
}

func (sp *spec) integer(n int64) string {
	sign, digits := "", ""
	switch sp.conv {
	case 'd', 'i':
		sign = sp.sign(n < 0)
		u := uint64(n)
		if n < 0 {
			u = -u
		}
		digits = strconv.FormatUint(u, 10)
	case 'u':
		digits = strconv.FormatUint(uint64(n), 10)
	case 'o':
		digits = strconv.FormatUint(uint64(n), 8)
	default:
		digits = strconv.FormatUint(uint64(n), 16)
		if sp.has('#') && n != 0 {
			sign = "0x"
		}
	}
	if n == 0 && sp.prec == 0 {
		digits = ""
	}
	if d := sp.prec - len(digits); d > 0 {
		digits = strings.Repeat("0", d) + digits
	}
	if sp.conv == 'o' && sp.has('#') && !strings.HasPrefix(digits, "0") {
		digits = "0" + digits
	}
	if sp.conv == 'X' {
		sign, digits = strings.ToUpper(sign), strings.ToUpper(digits)
	}
	return sp.pad(sign, digits, sp.prec < 0)
}

func (sp *spec) float(f float64) string {
	sign := sp.sign(math.Signbit(f) && f == f)
	upper := sp.conv < 'a'
	abs := math.Abs(f)
	var body string
	switch {
	case math.IsInf(f, 0):
		body = "inf"
	case f != f:
		body = "nan"
	case sp.conv|0x20 == 'a':
		body = hexFloat(abs, sp.prec)
		sign, body = sign+"0x", body[2:]
	default:
		prec := sp.prec
		if prec < 0 {
			prec = 6
		}
		if sp.has('#') {
			body = fmt.Sprintf("%#."+strconv.Itoa(prec)+string(sp.conv|0x20), abs)
		} else {
			if sp.conv|0x20 == 'g' && prec == 0 {
				prec = 1
			}
			body = strconv.FormatFloat(abs, sp.conv|0x20, prec, 64)
		}
	}
	if upper {
		sign, body = strings.ToUpper(sign), strings.ToUpper(body)
	}
	return sp.pad(sign, body, !math.IsInf(f, 0) && f == f)
}

// hexFloat is C's %a: strconv writes at least two exponent digits, C one.
func hexFloat(f float64, prec int) string {
	s := strconv.FormatFloat(f, 'x', prec, 64)
	if i := len(s) - 2; s[i] == '0' && (s[i-1] == '+' || s[i-1] == '-') {
		s = s[:i] + s[i+1:]
	}
	return s
}

func pointer(v Value) string {
	switch x := v.(type) {
	case *Table, *Function:
		return fmt.Sprintf("%p", x)
	case string:
		return fmt.Sprintf("%p", unsafe.StringData(x))
	}
	return "(null)"
}

// quote is %q: a literal that reads back as the same value.
func quote(c *Call, arg int) (string, error) {
	switch v := c.Args[arg].(type) {
	case nil, bool:
		return rawString(v), nil
	case int64:
		if v == math.MinInt64 {
			return "0x8000000000000000", nil
		}
		return rawString(v), nil
	case float64:
		switch {
		case math.IsInf(v, 1):
			return "1e9999", nil
		case math.IsInf(v, -1):
			return "-1e9999", nil
		case v != v:
			return "(0/0)", nil
		}
		return hexFloat(v, -1), nil
	case string:
		if err := c.s.allocString(len(v) * 2); err != nil {
			return "", err
		}
		var b strings.Builder
		b.WriteByte('"')
		for i := 0; i < len(v); i++ {
			switch ch := v[i]; {
			case ch == '"' || ch == '\\' || ch == '\n':
				b.WriteByte('\\')
				b.WriteByte(ch)
			case ch < 32 || ch == 127:
				if i+1 < len(v) && isDigit(v[i+1]) {
					fmt.Fprintf(&b, "\\%03d", ch)
				} else {
					fmt.Fprintf(&b, "\\%d", ch)
				}
			default:
				b.WriteByte(ch)
			}
		}
		b.WriteByte('"')
		return b.String(), nil
	}
	return "", c.ArgError(arg, "value has no literal form")
}
