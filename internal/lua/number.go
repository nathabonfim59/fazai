package lua

import (
	"math"
	"strconv"
	"strings"
)

const spaces = " \f\n\r\t\v"

func hexDigit(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// parseNumber reads a whole Lua numeral, with optional sign and outer spaces.
func parseNumber(s string) (Value, bool) {
	s = strings.Trim(s, spaces)
	neg, body := false, s
	if body != "" && (body[0] == '-' || body[0] == '+') {
		neg = body[0] == '-'
		body = body[1:]
	}
	if len(body) >= 2 && body[0] == '0' && body[1]|0x20 == 'x' {
		return parseHex(body[2:], neg)
	}
	if !validDecimal(body) {
		return nil, false
	}
	if strings.IndexAny(body, ".eE") < 0 {
		if i, ok := parseDecInt(body, neg); ok {
			return i, true
		}
	}
	f, _ := strconv.ParseFloat(body, 64) // out of range gives ±Inf or 0, as in C
	if neg {
		f = -f
	}
	return f, true
}

func parseDecInt(s string, neg bool) (int64, bool) {
	var a uint64
	for i := 0; i < len(s); i++ {
		d := uint64(s[i] - '0')
		if a > math.MaxInt64/10 || a*10+d > math.MaxInt64 {
			if neg && a == math.MaxInt64/10 && d == 8 && i == len(s)-1 {
				return math.MinInt64, true
			}
			return 0, false
		}
		a = a*10 + d
	}
	if neg {
		return -int64(a), true
	}
	return int64(a), true
}

// validDecimal keeps out what strconv takes and Lua doesn't: inf, nan, underscores.
func validDecimal(s string) bool {
	i, digits := 0, 0
	for ; i < len(s) && isDigit(s[i]); i++ {
		digits++
	}
	if i < len(s) && s[i] == '.' {
		for i++; i < len(s) && isDigit(s[i]); i++ {
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	return validExponent(s[i:], 'e')
}

func validExponent(s string, mark byte) bool {
	if s == "" {
		return true
	}
	if s[0]|0x20 != mark {
		return false
	}
	s = s[1:]
	if s != "" && (s[0] == '-' || s[0] == '+') {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

func parseHex(s string, neg bool) (Value, bool) {
	var a uint64
	i, digits := 0, 0
	for ; i < len(s); i++ {
		d, ok := hexDigit(s[i])
		if !ok {
			break
		}
		a = a<<4 | uint64(d) // hexadecimal integers wrap around
		digits++
	}
	if i == len(s) && digits > 0 {
		if neg {
			a = -a
		}
		return int64(a), true
	}
	if s[i:] == "" {
		return nil, false
	}
	if s[i] == '.' {
		for i++; i < len(s); i++ {
			if _, ok := hexDigit(s[i]); !ok {
				break
			}
			digits++
		}
	}
	if digits == 0 || !validExponent(s[i:], 'p') {
		return nil, false
	}
	text := "0x" + s
	if i == len(s) {
		text += "p0"
	}
	f, _ := strconv.ParseFloat(text, 64)
	if neg {
		f = -f
	}
	return f, true
}
