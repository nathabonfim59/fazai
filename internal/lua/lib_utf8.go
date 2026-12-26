package lua

var utf8Lib = []builtin{
	{"char", utf8Char}, {"codepoint", utf8Codepoint}, {"codes", utf8Codes}, {"len", utf8Len}, {"offset", utf8Offset},
}

// decodeUTF8 reads one sequence at the start of s. Unless lax, surrogates and
// values over 10FFFF are errors. The size is 0 for an error.
func decodeUTF8(s string, lax bool) (r uint32, size int) {
	if s == "" {
		return 0, 0
	}
	first := uint32(s[0])
	if first < 0x80 {
		return first, 1
	}
	limits := [...]uint32{1<<32 - 1, 0x80, 0x800, 0x10000, 0x200000, 0x4000000}
	n := 0
	for ; first&0x40 != 0; first <<= 1 {
		n++
		if n >= len(s) || s[n]&0xc0 != 0x80 {
			return 0, 0
		}
		r = r<<6 | uint32(s[n]&0x3f)
	}
	r |= (first & 0x7f) << (uint(n) * 5)
	if n == 0 || n > 5 || r > 0x7fffffff || r < limits[n] {
		return 0, 0
	}
	if !lax && (r > 0x10ffff || r >= 0xd800 && r <= 0xdfff) {
		return 0, 0
	}
	return r, n + 1
}

func isCont(s string, i int64) bool { return i < int64(len(s)) && s[i]&0xc0 == 0x80 }

// position turns a Lua position, negative from the end, into one from 1.
func position(i int64, size int) int64 {
	if i >= 0 {
		return i
	}
	if -i > int64(size) || i == -i {
		return 0
	}
	return int64(size) + i + 1
}

func utf8Char(c *Call) ([]Value, error) {
	var b []byte
	for i := range c.Args {
		n, err := c.Int(i)
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 0x7fffffff {
			return nil, c.ArgError(i, "value out of range")
		}
		b = appendUTF8(b, uint32(n))
	}
	if err := c.s.allocString(len(b)); err != nil {
		return nil, err
	}
	return c.ret(string(b)), nil
}

func utf8Codepoint(c *Call) ([]Value, error) {
	str, err := c.String(0)
	if err != nil {
		return nil, err
	}
	from, err := c.optInt(1, 1)
	if err != nil {
		return nil, err
	}
	from = position(from, len(str))
	to, err := c.optInt(2, from)
	if err != nil {
		return nil, err
	}
	to = position(to, len(str))
	if from < 1 {
		return nil, c.ArgError(1, "out of bounds")
	}
	if to > int64(len(str)) {
		return nil, c.ArgError(2, "out of bounds")
	}
	if to > from {
		if err := c.s.alloc((to - from + 1) * 16); err != nil { // at most one for every byte
			return nil, err
		}
	}
	var out []Value
	for i := from - 1; i < to; {
		r, size := decodeUTF8(str[i:], truthy(c.Arg(3)))
		if size == 0 {
			return nil, errf("invalid UTF-8 code")
		}
		out = append(out, int64(r))
		i += int64(size)
	}
	return out, nil
}

func utf8Len(c *Call) ([]Value, error) {
	str, err := c.String(0)
	if err != nil {
		return nil, err
	}
	i, err := c.optInt(1, 1)
	if err != nil {
		return nil, err
	}
	j, err := c.optInt(2, -1)
	if err != nil {
		return nil, err
	}
	i, j = position(i, len(str))-1, position(j, len(str))-1
	if i < 0 || i > int64(len(str)) {
		return nil, c.ArgError(1, "initial position out of bounds")
	}
	if j >= int64(len(str)) {
		return nil, c.ArgError(2, "final position out of bounds")
	}
	if err := c.s.work(len(str)); err != nil {
		return nil, err
	}
	n := int64(0)
	for i <= j {
		_, size := decodeUTF8(str[i:], truthy(c.Arg(3)))
		if size == 0 {
			return c.ret(nil, i+1), nil
		}
		i += int64(size)
		n++
	}
	return c.ret(n), nil
}

func utf8Offset(c *Call) ([]Value, error) {
	str, err := c.String(0)
	if err != nil {
		return nil, err
	}
	n, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	def := int64(1)
	if n < 0 {
		def = int64(len(str)) + 1
	}
	i, err := c.optInt(2, def)
	if err != nil {
		return nil, err
	}
	i = position(i, len(str)) - 1
	size := int64(len(str))
	if i < 0 || i > size {
		return nil, c.ArgError(2, "position out of bounds")
	}
	if err := c.s.work(len(str)); err != nil {
		return nil, err
	}
	if n == 0 {
		for i > 0 && isCont(str, i) {
			i--
		}
	} else {
		if isCont(str, i) {
			return nil, errf("initial position is a continuation byte")
		}
		for ; n < 0 && i > 0; n++ {
			for i--; i > 0 && isCont(str, i); i-- {
			}
		}
		if n > 0 {
			for n--; n > 0 && i < size; n-- {
				for i++; isCont(str, i); i++ {
				}
			}
		}
		if n != 0 {
			return c.ret(nil), nil
		}
	}
	if isCont(str, i) {
		return nil, errf("initial position is a continuation byte")
	}
	end := i
	for end++; isCont(str, end); end++ {
	}
	return c.ret(i+1, end), nil
}

func utf8Codes(c *Call) ([]Value, error) {
	str, err := c.String(0)
	if err != nil {
		return nil, err
	}
	if isCont(str, 0) {
		return nil, c.ArgError(0, "invalid UTF-8 code")
	}
	return c.ret(c.s.codes[boolInt(truthy(c.Arg(1)))], str, int64(0)), nil
}

// codesNext steps from the character at position n to the next one.
func codesNext(lax bool) GoFunc {
	return func(c *Call) ([]Value, error) {
		str, err := c.String(0)
		if err != nil {
			return nil, err
		}
		n, err := c.Int(1)
		if err != nil {
			return nil, err
		}
		size := int64(len(str))
		if n < 0 || n >= size {
			return nil, nil
		}
		from := n
		for isCont(str, n) {
			n++
		}
		if err := c.s.work(int(n - from)); err != nil || n >= size {
			return nil, err
		}
		r, used := decodeUTF8(str[n:], lax)
		if used == 0 || isCont(str, n+int64(used)) {
			return nil, errf("invalid UTF-8 code")
		}
		return c.ret(n+1, int64(r)), nil
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
