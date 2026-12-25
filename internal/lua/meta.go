package lua

import "strings"

const maxChain = 2000 // tables that __index or __newindex may lead through

func (s *State) metatable(v Value) *Table {
	switch x := v.(type) {
	case *Table:
		return x.meta
	case string:
		return s.stringMeta
	}
	return nil
}

func (s *State) metamethod(v Value, event string) Value {
	if mt := s.metatable(v); mt != nil {
		return mt.getStr(event)
	}
	return nil
}

func (s *State) binaryMeta(a, b Value, event string) Value {
	if mm := s.metamethod(a, event); mm != nil {
		return mm
	}
	return s.metamethod(b, event)
}

// index is obj[key]. st describes obj.
func (s *State) index(obj, key Value, st *site) (Value, error) {
	if k, ok := key.(string); ok && len(k) > longString {
		if err := s.work(len(k)); err != nil {
			return nil, err
		}
	}
	for i := range maxChain {
		var mm Value
		if t, ok := obj.(*Table); ok {
			v := t.get(key)
			if v != nil || t.meta == nil {
				return v, nil
			}
			if mm = t.meta.getStr("__index"); mm == nil {
				return nil, nil
			}
		} else if mm = s.metamethod(obj, "__index"); mm == nil {
			return nil, s.indexError(obj, i, st)
		}
		if fn, ok := mm.(*Function); ok {
			return s.meta1(st, "__index", fn, obj, key)
		}
		if err := s.tick(1); err != nil {
			return nil, err
		}
		obj = mm
	}
	return nil, s.fail(st, "'__index' chain too long; possible loop")
}

func (s *State) indexError(obj Value, step int, st *site) error {
	if step > 0 { // not the value named in the source
		return s.fail(st, "attempt to index a %s value", kindName(obj))
	}
	return s.fail(st, "attempt to index a %s value%s", kindName(obj), st.describe())
}

// setIndex is obj[key] = v.
func (s *State) setIndex(obj, key, v Value, st *site) error {
	if k, ok := key.(string); ok && len(k) > longString {
		if err := s.work(len(k)); err != nil {
			return err
		}
	}
	for i := range maxChain {
		var mm Value
		if t, ok := obj.(*Table); ok {
			if t.meta == nil {
				return s.rawSet(t, key, v, st)
			}
			if mm = t.meta.getStr("__newindex"); mm == nil || t.get(key) != nil {
				return s.rawSet(t, key, v, st)
			}
		} else if mm = s.metamethod(obj, "__newindex"); mm == nil {
			return s.indexError(obj, i, st)
		}
		if fn, ok := mm.(*Function); ok {
			_, err := s.callMeta(st, "__newindex", fn, obj, key, v)
			return err
		}
		if err := s.tick(1); err != nil {
			return err
		}
		obj = mm
	}
	return s.fail(st, "'__newindex' chain too long; possible loop")
}

func (s *State) rawSet(t *Table, key, v Value, st *site) error {
	grown, err := t.set(key, v)
	if err != nil {
		return s.fail(st, "table %s", err)
	}
	if grown > 0 {
		return s.alloc(grown)
	}
	return nil
}

func (s *State) newTable(narr, nhash int) (*Table, error) {
	t := &Table{owned: true}
	if err := s.alloc(tableBytes + int64(narr)*slotBytes + int64(nhash)*entryBytes); err != nil {
		return nil, err
	}
	if narr > 0 {
		t.arr = make([]Value, 0, narr)
	}
	if nhash > 0 {
		t.ents = make([]entry, 0, nhash)
	}
	return t, nil
}

func (s *State) length(v Value, st *site) (Value, error) {
	if str, ok := v.(string); ok {
		return int64(len(str)), nil
	}
	if mm := s.metamethod(v, "__len"); mm != nil {
		return s.meta1(st, "__len", mm, v, v)
	}
	if t, ok := v.(*Table); ok {
		return int64(t.Len()), nil
	}
	return nil, s.fail(st, "attempt to get length of a %s value%s", kindName(v), st.describe())
}

// lengthInt is # for the table library, which needs an integer.
func (s *State) lengthInt(v Value) (int64, error) {
	if t, ok := v.(*Table); ok && t.meta == nil {
		return int64(t.Len()), nil
	}
	n, err := s.length(v, nil)
	if err != nil {
		return 0, err
	}
	if i, ok := toInt(n); ok {
		return i, nil
	}
	return 0, errf("object length is not an integer")
}

// tostring is what the function of that name returns.
func (s *State) tostring(v Value) (string, error) {
	if t, ok := v.(*Table); ok && t.meta != nil {
		if mm := t.meta.getStr("__tostring"); mm != nil {
			r, err := s.meta1(nil, "__tostring", mm, v)
			if err != nil {
				return "", err
			}
			if str, ok := concatString(r); ok {
				return str, nil
			}
			return "", errf("'__tostring' must return a string")
		}
		if name, ok := t.meta.getStr("__name").(string); ok {
			return clip(name, 1000) + strings.TrimPrefix(rawString(v), "table"), nil
		}
	}
	return rawString(v), nil
}

// concat joins the n values on top of the stack and takes them off. names
// describes them for errors.
func (s *State) concat(n int, st *site, names []site) (Value, error) {
	base := s.top - n
	joined := false // the last value is a result, not an operand from the source
	for s.top-base > 1 {
		vals := s.stack[base:s.top]
		// Join as many strings and numbers from the end as there are.
		from := len(vals)
		for from > 0 && joinable(vals[from-1]) {
			from--
		}
		if len(vals)-from >= 2 {
			if err := s.join(vals[from:]); err != nil {
				return nil, err
			}
			joined = true
			s.popTo(base + from + 1)
			continue
		}
		last := len(vals) - 1
		a, b := vals[last-1], vals[last]
		mm := s.binaryMeta(a, b, "__concat")
		if mm == nil {
			bad := last - 1
			if _, ok := concatString(a); ok {
				bad = last
			}
			var name site
			if bad < len(names) && !(joined && bad == last) {
				name = names[bad]
			}
			return nil, s.fail(st, "attempt to concatenate a %s value%s", kindName(vals[bad]), name.describe())
		}
		v, err := s.meta1(st, "__concat", mm, a, b)
		if err != nil {
			return nil, err
		}
		joined = true
		s.stack[base+last-1] = v
		s.popTo(base + last)
	}
	v := s.stack[base]
	s.popTo(base)
	return v, nil
}

func joinable(v Value) bool {
	switch v.(type) {
	case string, int64, float64:
		return true
	}
	return false
}

// join replaces the first of vals with all of them as one string.
func (s *State) join(vals []Value) error {
	size := 0
	for i, v := range vals {
		str, ok := v.(string)
		if !ok {
			str, _ = concatString(v)
			vals[i] = str
		}
		size += len(str)
	}
	if err := s.allocString(size); err != nil {
		return err
	}
	if len(vals) == 2 {
		vals[0] = vals[0].(string) + vals[1].(string)
		return nil
	}
	var b strings.Builder
	b.Grow(size)
	for _, v := range vals {
		b.WriteString(v.(string))
	}
	vals[0] = b.String()
	return nil
}

// closeVar runs __close of a to-be-closed value. err is what ended the block,
// and the result is what goes on.
func (s *State) closeVar(v Value, st *site, err error) error {
	if !truthy(v) || isFatal(err) {
		return err
	}
	mm := s.metamethod(v, "__close") // nil if it was taken away; the call says so
	var cerr error
	if e, ok := err.(*Error); ok {
		top := s.top
		if perr := s.push(e.Value); perr != nil { // keeps it counted as in use
			return perr
		}
		defer func() { s.popTo(top) }()
		_, cerr = s.callMeta(st, "__close", mm, v, e.Value)
	} else {
		_, cerr = s.callMeta(st, "__close", mm, v)
	}
	if cerr != nil {
		return cerr
	}
	return err
}
