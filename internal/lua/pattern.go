package lua

import "bytes"

const (
	maxCaptures  = 32
	maxMatchCall = 200 // nested calls while matching, as in Lua
	capPosition  = -2
	capOpen      = -1
)

// matcher runs one pattern over one subject. Positions are byte offsets, and
// -1 means no match. The first error stops everything.
type matcher struct {
	s        *State
	src, pat string
	level    int
	depth    int
	caps     [maxCaptures]struct{ at, size int }
	err      error
}

func (m *matcher) fail(format string, args ...any) int {
	if m.err == nil {
		m.err = errf(format, args...)
	}
	return -1
}

func (m *matcher) spend(n int) bool {
	if m.err != nil {
		return false
	}
	if err := m.s.tick(int64(n)); err != nil {
		m.err = err
		return false
	}
	return true
}

// start matches the whole pattern from p at subject offset s.
func (m *matcher) start(s, p int) int {
	m.level, m.depth = 0, 0
	return m.match(s, p)
}

func (m *matcher) match(s, p int) int {
	if m.depth++; m.depth > maxMatchCall {
		return m.fail("pattern too complex")
	}
	defer func() { m.depth-- }()
	for p < len(m.pat) {
		if !m.spend(1) {
			return -1
		}
		switch m.pat[p] {
		case '(':
			if p+1 < len(m.pat) && m.pat[p+1] == ')' {
				return m.open(s, p+2, capPosition)
			}
			return m.open(s, p+1, capOpen)
		case ')':
			return m.close(s, p+1)
		case '$':
			if p+1 == len(m.pat) {
				if s == len(m.src) {
					return s
				}
				return -1
			}
		case '%':
			if p+1 < len(m.pat) {
				switch next := m.pat[p+1]; {
				case next == 'b':
					if s = m.balance(s, p+2); s < 0 {
						return -1
					}
					p += 4
					continue
				case next == 'f':
					end, ok := m.frontier(s, p+2)
					if !ok {
						return -1
					}
					p = end
					continue
				case isDigit(next):
					if s = m.backref(s, next); s < 0 {
						return -1
					}
					p += 2
					continue
				}
			}
		}
		end := m.classEnd(p)
		if end < 0 {
			return -1
		}
		suffix := byte(0)
		if end < len(m.pat) {
			suffix = m.pat[end]
		}
		switch suffix {
		case '?':
			if m.single(s, p, end) {
				if r := m.match(s+1, end+1); r >= 0 || m.err != nil {
					return r
				}
			}
			p = end + 1
		case '+':
			if !m.single(s, p, end) {
				return -1
			}
			return m.greedy(s+1, p, end)
		case '*':
			return m.greedy(s, p, end)
		case '-':
			return m.lazy(s, p, end)
		default:
			if !m.single(s, p, end) {
				return -1
			}
			s++
			p = end
		}
	}
	return s
}

func (m *matcher) greedy(s, p, end int) int {
	i := 0
	for m.single(s+i, p, end) {
		i++
		if !m.spend(1) {
			return -1
		}
	}
	for ; i >= 0; i-- {
		if r := m.match(s+i, end+1); r >= 0 || m.err != nil {
			return r
		}
	}
	return -1
}

func (m *matcher) lazy(s, p, end int) int {
	for {
		if r := m.match(s, end+1); r >= 0 || m.err != nil {
			return r
		}
		if !m.single(s, p, end) {
			return -1
		}
		s++
	}
}

func (m *matcher) open(s, p, what int) int {
	if m.level >= maxCaptures {
		return m.fail("too many captures")
	}
	m.caps[m.level].at, m.caps[m.level].size = s, what
	m.level++
	r := m.match(s, p)
	if r < 0 {
		m.level--
	}
	return r
}

func (m *matcher) close(s, p int) int {
	for l := m.level - 1; l >= 0; l-- {
		if m.caps[l].size == capOpen {
			m.caps[l].size = s - m.caps[l].at
			r := m.match(s, p)
			if r < 0 {
				m.caps[l].size = capOpen
			}
			return r
		}
	}
	return m.fail("invalid pattern capture")
}

// classEnd returns the offset after the single-character class at p.
func (m *matcher) classEnd(p int) int {
	c := m.pat[p]
	p++
	switch c {
	case '%':
		if p == len(m.pat) {
			return m.fail("malformed pattern (ends with '%%')")
		}
		return p + 1
	case '[':
		start := p
		if p < len(m.pat) && m.pat[p] == '^' {
			p++
		}
		for first := true; first || p >= len(m.pat) || m.pat[p] != ']'; first = false {
			if p >= len(m.pat) {
				return m.fail("malformed pattern (missing ']')")
			}
			c := m.pat[p]
			p++
			if c == '%' {
				p++
			}
		}
		if !m.spend((p - start) / 16) {
			return -1
		}
		return p + 1
	}
	return p
}

func (m *matcher) single(s, p, end int) bool {
	if s >= len(m.src) {
		return false
	}
	c := m.src[s]
	switch m.pat[p] {
	case '.':
		return true
	case '%':
		return classMatch(c, m.pat[p+1])
	case '[':
		if end-p > 32 && !m.spend((end-p)/16) {
			return false
		}
		return setMatch(c, m.pat[p+1:end-1])
	}
	return m.pat[p] == c
}

func classMatch(c, class byte) bool {
	var in bool
	switch class | 0x20 {
	case 'a':
		in = c|0x20 >= 'a' && c|0x20 <= 'z'
	case 'c':
		in = c < 32 || c == 127
	case 'd':
		in = isDigit(c)
	case 'g':
		in = c > 32 && c < 127
	case 'l':
		in = c >= 'a' && c <= 'z'
	case 'p':
		in = c > 32 && c < 127 && !isDigit(c) && !(c|0x20 >= 'a' && c|0x20 <= 'z')
	case 's':
		in = c == ' ' || c >= '\t' && c <= '\r'
	case 'u':
		in = c >= 'A' && c <= 'Z'
	case 'w':
		in = isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'z'
	case 'z':
		in = c == 0
	case 'x':
		_, in = hexDigit(c)
	default:
		return class == c
	}
	if class >= 'A' && class <= 'Z' {
		return !in
	}
	return in
}

// setMatch tests c against the inside of [...].
func setMatch(c byte, set string) bool {
	want := true
	i := 0
	if set != "" && set[0] == '^' {
		want = false
		i++
	}
	for i < len(set) {
		switch {
		case set[i] == '%' && i+1 < len(set):
			if classMatch(c, set[i+1]) {
				return want
			}
			i += 2
		case i+2 < len(set) && set[i+1] == '-':
			if set[i] <= c && c <= set[i+2] {
				return want
			}
			i += 3
		default:
			if set[i] == c {
				return want
			}
			i++
		}
	}
	return !want
}

func (m *matcher) balance(s, p int) int {
	if p+1 >= len(m.pat) {
		return m.fail("malformed pattern (missing arguments to '%%b')")
	}
	if s >= len(m.src) || m.src[s] != m.pat[p] {
		return -1
	}
	open, end, depth := m.pat[p], m.pat[p+1], 1
	for i := s + 1; i < len(m.src); i++ {
		if i&255 == 0 && !m.spend(32) {
			return -1
		}
		switch m.src[i] {
		case end:
			if depth--; depth == 0 {
				return i + 1
			}
		case open:
			depth++
		}
	}
	return -1
}

func (m *matcher) frontier(s, p int) (int, bool) {
	if p >= len(m.pat) || m.pat[p] != '[' {
		return m.fail("missing '[' after '%%f' in pattern"), false
	}
	end := m.classEnd(p)
	if end < 0 {
		return -1, false
	}
	var before, here byte
	if s > 0 {
		before = m.src[s-1]
	}
	if s < len(m.src) {
		here = m.src[s]
	}
	set := m.pat[p+1 : end-1]
	return end, !setMatch(before, set) && setMatch(here, set)
}

func (m *matcher) backref(s int, digit byte) int {
	l := int(digit) - '1'
	if l < 0 || l >= m.level || m.caps[l].size == capOpen {
		return m.fail("invalid capture index %%%d", l+1)
	}
	size := m.caps[l].size
	if size < 0 { // a position capture never matches text
		return -1
	}
	if !m.spend(size / copyPerStep) {
		return -1
	}
	at := m.caps[l].at
	if len(m.src)-s >= size && m.src[at:at+size] == m.src[s:s+size] {
		return s + size
	}
	return -1
}

// capture returns capture i; with none in the pattern, the first is the match.
func (m *matcher) capture(i, s, e int) (Value, error) {
	if i >= m.level {
		if i != 0 {
			return nil, errf("invalid capture index %%%d", i+1)
		}
		return m.s.slice(m.src, s, e)
	}
	c := m.caps[i]
	switch c.size {
	case capPosition:
		return int64(c.at) + 1, nil
	case capOpen:
		return nil, errf("unfinished capture")
	}
	return m.s.slice(m.src, c.at, c.at+c.size)
}

// captures appends all captures, or the whole match if there are none.
func (m *matcher) captures(out []Value, s, e int) ([]Value, error) {
	// Nothing holds the copies until all are made, so check their size at once.
	size := int64(0)
	for _, c := range m.caps[:m.level] {
		size += int64(max(c.size, 0))
	}
	if m.level > 1 && size > longString {
		if err := m.s.alloc(size); err != nil {
			return nil, err
		}
	}
	for i := range max(m.level, 1) {
		v, err := m.capture(i, s, e)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// output collects text that a builtin builds while it may call back into Lua.
// The script pays for it as it grows.
type output struct {
	s   *State
	buf bytes.Buffer
	pin int64
}

func (o *output) add(str string) error {
	if err := o.s.alloc(int64(len(str))); err != nil {
		return err
	}
	o.buf.WriteString(str)
	if n := int64(o.buf.Cap()); n != o.pin {
		o.s.pinned += n - o.pin
		o.pin = n
	}
	return nil
}

// done lets go of the memory; defer it.
func (o *output) done() { o.s.pinned -= o.pin }

func (o *output) string() (string, error) {
	if err := o.s.allocString(o.buf.Len()); err != nil {
		return "", err
	}
	return o.buf.String(), nil
}
