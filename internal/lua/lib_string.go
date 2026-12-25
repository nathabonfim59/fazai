package lua

import (
	"math"
	"strings"
)

var stringLib = []builtin{
	{"byte", stringByte}, {"char", stringChar}, {"find", stringFind}, {"format", stringFormat},
	{"gmatch", stringGmatch}, {"gsub", stringGsub}, {"len", stringLen}, {"lower", stringLower},
	{"match", stringMatch}, {"rep", stringRep}, {"reverse", stringReverse}, {"sub", stringSub},
	{"upper", stringUpper},
}

// span turns Lua's inclusive positions i and j into s[from:to].
func span(i, j int64, size int) (from, to int64) {
	n := int64(size)
	switch {
	case i > 0:
	case i == 0 || i < -n:
		i = 1
	default:
		i = n + i + 1
	}
	switch {
	case j > n:
		j = n
	case j >= 0:
	case j < -n:
		j = 0
	default:
		j = n + j + 1
	}
	if i > j {
		return 0, 0
	}
	return i - 1, j
}

func (c *Call) span(defI, defJ int64) (str string, from, to int64, err error) {
	if str, err = c.String(0); err != nil {
		return
	}
	i, err := c.optInt(1, defI)
	if err != nil {
		return
	}
	if defJ == 0 {
		defJ = i
	}
	j, err := c.optInt(2, defJ)
	if err != nil {
		return
	}
	from, to = span(i, j, len(str))
	return
}

func stringSub(c *Call) ([]Value, error) {
	if _, err := c.String(0); err != nil {
		return nil, err
	}
	if _, err := c.Int(1); err != nil {
		return nil, err
	}
	str, from, to, err := c.span(1, -1)
	if err != nil {
		return nil, err
	}
	part, err := c.s.slice(str, int(from), int(to))
	return c.ret(part), err
}

// slice copies a part of a string, so that a small part doesn't keep a big
// string alive where the memory count can't see it.
func (s *State) slice(str string, from, to int) (string, error) {
	if to-from == len(str) {
		return str, nil
	}
	if to-from <= 1 {
		return oneByte(str[from:to]), nil
	}
	if err := s.allocString(to - from); err != nil {
		return "", err
	}
	return strings.Clone(str[from:to]), nil
}

const allBytes = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f" +
	"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f" +
	" !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~\x7f"

// oneByte finds a shared copy of a string of at most one byte.
func oneByte(s string) string {
	if s == "" {
		return ""
	}
	if b := s[0]; b < 0x80 {
		return allBytes[b : b+1]
	}
	return strings.Clone(s)
}

func stringByte(c *Call) ([]Value, error) {
	str, from, to, err := c.span(1, 0)
	if err != nil {
		return nil, err
	}
	if to-from == 1 {
		return c.ret(int64(str[from])), nil
	}
	if to-from >= maxStack {
		return nil, errf("string slice too long")
	}
	if err := c.s.alloc((to - from) * 16); err != nil {
		return nil, err
	}
	out := make([]Value, 0, to-from)
	for _, b := range []byte(str[from:to]) {
		out = append(out, int64(b))
	}
	return out, nil
}

func stringChar(c *Call) ([]Value, error) {
	if err := c.s.allocString(len(c.Args)); err != nil {
		return nil, err
	}
	b := make([]byte, len(c.Args))
	for i := range c.Args {
		n, err := c.Int(i)
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 255 {
			return nil, c.ArgError(i, "value out of range")
		}
		b[i] = byte(n)
	}
	return c.ret(string(b)), nil
}

func stringLen(c *Call) ([]Value, error) {
	str, err := c.String(0)
	return c.ret(int64(len(str))), err
}

// mapped copies the string with every byte changed by f, which gets the
// position too.
func mapped(c *Call, f func(str string, i int) byte) ([]Value, error) {
	str, err := c.String(0)
	if err != nil {
		return nil, err
	}
	if err := c.s.allocString(len(str)); err != nil {
		return nil, err
	}
	b := make([]byte, len(str))
	for i := range b {
		b[i] = f(str, i)
	}
	return c.ret(string(b)), nil
}

func stringLower(c *Call) ([]Value, error) {
	return mapped(c, func(s string, i int) byte {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return s[i] + 32
		}
		return s[i]
	})
}

func stringUpper(c *Call) ([]Value, error) {
	return mapped(c, func(s string, i int) byte {
		if s[i] >= 'a' && s[i] <= 'z' {
			return s[i] - 32
		}
		return s[i]
	})
}

func stringReverse(c *Call) ([]Value, error) {
	return mapped(c, func(s string, i int) byte { return s[len(s)-1-i] })
}

func stringRep(c *Call) ([]Value, error) {
	str, err := c.String(0)
	if err != nil {
		return nil, err
	}
	n, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	sep, err := c.optString(2, "")
	if err != nil {
		return nil, err
	}
	unit := int64(len(str) + len(sep))
	if n <= 0 || unit == 0 {
		return c.ret(""), nil
	}
	if n > math.MaxInt64/unit {
		return nil, errf("resulting string too large")
	}
	if err := c.s.alloc(n * unit); err != nil {
		return nil, err
	}
	if sep == "" {
		return c.ret(strings.Repeat(str, int(n))), nil
	}
	return c.ret(strings.Repeat(str+sep, int(n-1)) + str), nil
}
