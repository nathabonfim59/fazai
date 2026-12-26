package lua

import "math"

var tableLib = []builtin{
	{"concat", tableConcat}, {"create", tableCreate}, {"insert", tableInsert}, {"move", tableMove},
	{"pack", tablePack}, {"remove", tableRemove}, {"sort", tableSort}, {"unpack", tableUnpack},
}

// geti and seti are t[i] with metamethods.
func (s *State) geti(v Value, i int64) (Value, error) {
	if t, ok := v.(*Table); ok && t.meta == nil {
		return t.getInt(i), nil
	}
	return s.index(v, i, nil)
}

func (s *State) seti(t *Table, i int64, x Value) error {
	if t.meta == nil {
		if grown := t.setInt(i, x); grown > 0 {
			return s.alloc(grown)
		}
		return nil
	}
	return s.setIndex(t, i, x, nil)
}

func (c *Call) tableAndLen() (*Table, int64, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, 0, err
	}
	n, err := c.s.lengthInt(t)
	return t, n, err
}

func tableInsert(c *Call) ([]Value, error) {
	t, n, err := c.tableAndLen()
	if err != nil {
		return nil, err
	}
	end := n + 1 // wraps for a silly __len, and then pos is out of bounds
	switch len(c.Args) {
	case 2:
		return nil, c.s.seti(t, end, c.Args[1])
	case 3:
	default:
		return nil, errf("wrong number of arguments to '%s'", c.calledAs())
	}
	pos, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	if uint64(pos)-1 >= uint64(end) {
		return nil, c.ArgError(1, "position out of bounds")
	}
	if t.meta == nil && n == int64(len(t.arr)) && pos <= n && t.arr[n-1] != nil {
		if err := c.s.tick((n - pos) / 32); err != nil {
			return nil, err
		}
		if err := c.s.seti(t, end, t.arr[n-1]); err != nil {
			return nil, err
		}
		if n <= int64(len(t.arr)) {
			copy(t.arr[pos:n], t.arr[pos-1:n-1])
			t.arr[pos-1] = c.Args[2]
			return nil, nil
		}
	}
	for i := end; i > pos; i-- {
		if err := c.move1(t, i-1, t, i); err != nil {
			return nil, err
		}
	}
	return nil, c.s.seti(t, pos, c.Args[2])
}

func (c *Call) move1(from *Table, i int64, to *Table, j int64) error {
	if err := c.s.tick(1); err != nil {
		return err
	}
	v, err := c.s.geti(from, i)
	if err != nil {
		return err
	}
	return c.s.seti(to, j, v)
}

func tableRemove(c *Call) ([]Value, error) {
	t, n, err := c.tableAndLen()
	if err != nil {
		return nil, err
	}
	pos, err := c.optInt(1, n)
	if err != nil {
		return nil, err
	}
	if pos != n && uint64(pos)-1 > uint64(n) {
		return nil, c.ArgError(1, "position out of bounds")
	}
	v, err := c.s.geti(t, pos)
	if err != nil {
		return nil, err
	}
	if t.meta == nil && pos >= 1 && pos <= n && n <= int64(len(t.arr)) {
		if err := c.s.tick((n - pos) / 32); err != nil {
			return nil, err
		}
		copy(t.arr[pos-1:n-1], t.arr[pos:n])
		t.arr[n-1] = nil
		return c.ret(v), nil
	}
	for ; pos < n; pos++ {
		if err := c.move1(t, pos+1, t, pos); err != nil {
			return nil, err
		}
	}
	return c.ret(v), c.s.seti(t, pos, nil)
}

func tableConcat(c *Call) ([]Value, error) {
	t, n, err := c.tableAndLen()
	if err != nil {
		return nil, err
	}
	sep, err := c.optString(1, "")
	if err != nil {
		return nil, err
	}
	i, err := c.optInt(2, 1)
	if err != nil {
		return nil, err
	}
	if n, err = c.optInt(3, n); err != nil {
		return nil, err
	}
	out := &output{s: c.s}
	defer out.done()
	for ; i <= n; i++ {
		if err := c.s.tick(1); err != nil {
			return nil, err
		}
		v, err := c.s.geti(t, i)
		if err != nil {
			return nil, err
		}
		text, ok := concatString(v)
		if !ok {
			return nil, errf("invalid value (%s) at index %d in table for 'concat'", kindName(v), i)
		}
		if err := out.add(text); err != nil {
			return nil, err
		}
		if i == n {
			break // also keeps i from wrapping
		}
		if err := out.add(sep); err != nil {
			return nil, err
		}
	}
	res, err := out.string()
	return c.ret(res), err
}

func tablePack(c *Call) ([]Value, error) {
	t, err := c.s.newTable(len(c.Args), 1)
	if err != nil {
		return nil, err
	}
	t.arr = append(t.arr, c.Args...)
	t.setStr("n", "n", int64(len(c.Args)))
	return c.ret(t), nil
}

func tableUnpack(c *Call) ([]Value, error) {
	t := c.Arg(0)
	i, err := c.optInt(1, 1)
	if err != nil {
		return nil, err
	}
	var j int64
	if c.Arg(2) != nil {
		j, err = c.Int(2)
	} else {
		j, err = c.s.lengthInt(t)
	}
	if err != nil {
		return nil, err
	}
	if i > j {
		return nil, nil
	}
	if uint64(j)-uint64(i) >= maxStack {
		return nil, errf("too many results to unpack")
	}
	if err := c.s.alloc((j - i + 1) * 16); err != nil {
		return nil, err
	}
	// On the stack, the values count as in use while __index runs.
	base, out := c.s.top, &Table{arr: make([]Value, 0, j-i+1)}
	if err := c.s.push(out); err != nil {
		return nil, err
	}
	for k := i; ; k++ {
		v, err := c.s.geti(t, k)
		if err != nil {
			return nil, err
		}
		out.arr = append(out.arr, v)
		if err := c.s.tick(int64(len(out.arr) & 1)); err != nil {
			return nil, err
		}
		if k == j {
			c.s.popTo(base)
			return out.arr, nil
		}
	}
}

func tableMove(c *Call) ([]Value, error) {
	from, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	f, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	e, err := c.Int(2)
	if err != nil {
		return nil, err
	}
	t, err := c.Int(3)
	if err != nil {
		return nil, err
	}
	to := from
	if c.Arg(4) != nil {
		if to, err = c.Table(4); err != nil {
			return nil, err
		}
	}
	if e < f {
		return c.ret(to), nil
	}
	if f <= 0 && e >= math.MaxInt64+f {
		return nil, c.ArgError(2, "too many elements to move")
	}
	n := e - f + 1
	if t > math.MaxInt64-n+1 {
		return nil, c.ArgError(3, "destination wrap around")
	}
	if t > e || t <= f || to != from {
		for i := range n {
			if err := c.move1(from, f+i, to, t+i); err != nil {
				return nil, err
			}
		}
	} else {
		for i := n - 1; i >= 0; i-- {
			if err := c.move1(from, f+i, to, t+i); err != nil {
				return nil, err
			}
		}
	}
	return c.ret(to), nil
}

func tableCreate(c *Call) ([]Value, error) {
	narr, err := c.Int(0)
	if err != nil {
		return nil, err
	}
	nhash, err := c.optInt(1, 0)
	if err != nil {
		return nil, err
	}
	for i, n := range []int64{narr, nhash} {
		if n < 0 || n > math.MaxInt32 {
			return nil, c.ArgError(i, "out of range")
		}
	}
	t, err := c.s.newTable(int(narr), int(nhash))
	return c.ret(t), err
}
