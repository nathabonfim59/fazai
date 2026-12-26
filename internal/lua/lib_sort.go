package lua

import "math"

// sorter is the quicksort of Lua's table.sort, so equal elements end up in the
// same order. It works on a copy that is written back at the end.
type sorter struct {
	s    *State
	a    []Value
	less Value // nil for <
}

func tableSort(c *Call) ([]Value, error) {
	t, n, err := c.tableAndLen()
	if err != nil {
		return nil, err
	}
	if n < 2 {
		return nil, nil
	}
	if n >= math.MaxInt32 {
		return nil, c.ArgError(0, "array too big")
	}
	less := c.Arg(1)
	if less != nil {
		if less, err = c.Function(1); err != nil {
			return nil, err
		}
	}
	tmp, err := c.s.newTable(int(n), 0)
	if err != nil {
		return nil, err
	}
	// On the stack, the copy counts as memory in use.
	base := c.s.top
	if err := c.s.push(tmp); err != nil {
		return nil, err
	}
	for i := range n {
		v, err := c.s.geti(t, i+1)
		if err != nil {
			return nil, err
		}
		tmp.arr = append(tmp.arr, v)
		if err := c.s.tick(i & 1); err != nil {
			return nil, err
		}
	}
	o := &sorter{c.s, tmp.arr, less}
	if err := o.sort(0, len(o.a)-1); err != nil {
		return nil, err
	}
	for i, v := range o.a {
		if err := c.s.seti(t, int64(i)+1, v); err != nil {
			return nil, err
		}
	}
	c.s.popTo(base)
	return nil, nil
}

func (o *sorter) before(i, j Value) (bool, error) {
	if err := o.s.tick(1); err != nil {
		return false, err
	}
	if o.less == nil {
		return o.s.less(i, j, nil)
	}
	v, err := o.s.call1(nil, o.less, i, j)
	return truthy(v), err
}

func (o *sorter) swap(i, j int) { o.a[i], o.a[j] = o.a[j], o.a[i] }

// order swaps a[i] and a[j] if they are the wrong way round.
func (o *sorter) order(i, j int) error {
	wrong, err := o.before(o.a[j], o.a[i])
	if wrong && err == nil {
		o.swap(i, j)
	}
	return err
}

func (o *sorter) sort(lo, up int) error {
	for lo < up {
		if err := o.order(lo, up); err != nil {
			return err
		}
		if up-lo == 1 {
			return nil
		}
		p := lo + (up-lo)/2
		wrong, err := o.before(o.a[p], o.a[lo])
		if err != nil {
			return err
		}
		if wrong {
			o.swap(p, lo)
		} else if err := o.order(p, up); err != nil {
			return err
		}
		if up-lo == 2 {
			return nil
		}
		o.swap(p, up-1)
		if p, err = o.partition(lo, up); err != nil {
			return err
		}
		// Recurse into the smaller part only, so the depth stays logarithmic.
		if p-lo < up-p {
			if err := o.sort(lo, p-1); err != nil {
				return err
			}
			lo = p + 1
		} else {
			if err := o.sort(p+1, up); err != nil {
				return err
			}
			up = p - 1
		}
	}
	return nil
}

func (o *sorter) partition(lo, up int) (int, error) {
	pivot := o.a[up-1]
	i, j := lo, up-1
	for {
		for i++; ; i++ {
			ok, err := o.before(o.a[i], pivot)
			if err != nil {
				return 0, err
			}
			if !ok {
				break
			}
			if i == up-1 {
				return 0, errf("invalid order function for sorting")
			}
		}
		for j--; ; j-- {
			ok, err := o.before(pivot, o.a[j])
			if err != nil {
				return 0, err
			}
			if !ok {
				break
			}
			if j < i {
				return 0, errf("invalid order function for sorting")
			}
		}
		if j < i {
			o.swap(up-1, i)
			return i, nil
		}
		o.swap(i, j)
	}
}
