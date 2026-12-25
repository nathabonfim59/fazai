package lua

import "errors"

// Table is a Lua table. Its exported methods ignore metatables.
//
// Values 1..len(arr) live in arr, everything else in ents in the order it was
// added. A removed entry keeps its key with a nil value, so a traversal can go
// on from it; the leftovers are dropped when the table next has to grow.
type Table struct {
	arr     []Value
	ents    []entry
	strs    map[string]int32 // index of ents, only once there are more than smallTable
	others  map[Value]int32
	indexed bool
	owned   bool // its size has been counted by a State
	dead    int  // entries with a nil value
	border  int  // where Len last found one
	meta    *Table
	mark    uint32
}

type entry struct{ key, val Value }

const (
	smallTable  = 8
	tableBytes  = 160
	slotBytes   = 24 // an array slot and its boxed number
	entryBytes  = 40
	indexBytes  = 40
	sparseCheck = 64
)

var (
	errNilKey = errors.New("index is nil")
	errNaNKey = errors.New("index is NaN")
	errKey    = errors.New("this value can't be a table key")
)

// NewTable makes an empty table.
func NewTable() *Table { return &Table{} }

func (t *Table) size() int64 {
	n := int64(tableBytes) + int64(cap(t.arr))*slotBytes + int64(cap(t.ents))*entryBytes
	if t.indexed {
		n += int64(cap(t.ents)) * indexBytes
	}
	return n
}

func (t *Table) find(k Value) int {
	if s, ok := k.(string); ok {
		return t.findStr(s)
	}
	if t.indexed {
		if i, ok := t.others[k]; ok {
			return int(i)
		}
		return -1
	}
	for i := range t.ents {
		if t.ents[i].key == k {
			return i
		}
	}
	return -1
}

func (t *Table) findStr(s string) int {
	if t.indexed {
		if i, ok := t.strs[s]; ok {
			return int(i)
		}
		return -1
	}
	for i := range t.ents {
		if k, ok := t.ents[i].key.(string); ok && k == s {
			return i
		}
	}
	return -1
}

func (t *Table) getStr(s string) Value {
	if i := t.findStr(s); i >= 0 {
		return t.ents[i].val
	}
	return nil
}

func (t *Table) getInt(k int64) Value {
	if uint64(k)-1 < uint64(len(t.arr)) {
		return t.arr[k-1]
	}
	if len(t.ents) == 0 {
		return nil
	}
	if i := t.find(k); i >= 0 {
		return t.ents[i].val
	}
	return nil
}

// get reads a normalized key.
func (t *Table) get(k Value) Value {
	switch x := k.(type) {
	case string:
		return t.getStr(x)
	case int64:
		return t.getInt(x)
	case nil:
		return nil
	case float64:
		if i, ok := floatToInt(x); ok {
			return t.getInt(i)
		}
		if x != x {
			return nil
		}
	case bool, *Table, *Function:
	default:
		if !hashable(k) {
			return nil
		}
	}
	if i := t.find(k); i >= 0 {
		return t.ents[i].val
	}
	return nil
}

// Get returns the value at k, or nil.
func (t *Table) Get(k Value) Value { return t.get(normalize(k)) }

// Set stores v at k; nil removes. The key can't be nil or NaN.
func (t *Table) Set(k, v Value) error {
	_, err := t.set(normalize(k), normalize(v))
	return err
}

// Append stores v after the last element.
func (t *Table) Append(v Value) { t.setInt(int64(t.Len())+1, normalize(v)) }

// set stores and returns how many bytes the table grew.
func (t *Table) set(k, v Value) (int64, error) {
	switch x := k.(type) {
	case string:
		return t.setStr(x, k, v), nil
	case int64:
		return t.setInt(x, v), nil
	case nil:
		return 0, errNilKey
	case float64:
		if i, ok := floatToInt(x); ok {
			return t.setInt(i, v), nil
		}
		if x != x {
			return 0, errNaNKey
		}
	case bool, *Table, *Function:
	default:
		if !hashable(k) {
			return 0, errKey
		}
	}
	return t.setAt(t.find(k), k, v), nil
}

func (t *Table) setStr(s string, boxed, v Value) int64 {
	return t.setAt(t.findStr(s), boxed, v)
}

// setAt stores at entry i, or adds the key when i is negative.
func (t *Table) setAt(i int, k, v Value) int64 {
	if i < 0 {
		if v == nil {
			return 0
		}
		return t.insert(k, v)
	}
	e := &t.ents[i]
	if (e.val == nil) != (v == nil) {
		if v == nil {
			t.dead++
		} else {
			t.dead--
		}
	}
	e.val = v
	return 0
}

func (t *Table) setInt(k int64, v Value) int64 {
	if uint64(k)-1 < uint64(len(t.arr)) {
		t.arr[k-1] = v
		return 0
	}
	i := -1
	if len(t.ents) > 0 {
		i = t.find(k)
	}
	if i >= 0 || v == nil || k != int64(len(t.arr))+1 {
		return t.setAt(i, k, v)
	}
	if n := len(t.arr); n >= sparseCheck && n == cap(t.arr) && t.sparse() {
		return t.demote() + t.insert(k, v)
	}
	before := cap(t.arr)
	t.arr = append(t.arr, v)
	if len(t.ents) > t.dead {
		t.migrate()
	}
	return int64(cap(t.arr)-before) * slotBytes
}

// migrate moves the values that follow the array part into it.
func (t *Table) migrate() {
	for {
		i := t.find(int64(len(t.arr)) + 1)
		if i < 0 || t.ents[i].val == nil {
			return
		}
		t.arr = append(t.arr, t.ents[i].val)
		t.ents[i].val = nil
		t.dead++
	}
}

func (t *Table) sparse() bool {
	used := 0
	for _, v := range t.arr {
		if v != nil {
			used++
		}
	}
	return used < len(t.arr)/4
}

// demote turns a mostly empty array part into entries, so a queue that moves
// through the integers doesn't grow forever.
func (t *Table) demote() int64 {
	before := t.size()
	old := t.arr
	t.arr = nil
	t.border = 0
	for i, v := range old {
		if v != nil {
			k := Value(int64(i) + 1)
			t.setAt(t.find(k), k, v)
		}
	}
	return max(0, t.size()-before)
}

func (t *Table) insert(k, v Value) int64 {
	n := len(t.ents)
	if t.dead > 0 && ((n == smallTable && !t.indexed) || (n == cap(t.ents) && t.dead >= n/2)) {
		t.compact()
		n = len(t.ents)
	}
	before := t.size()
	if n == 0 && t.ents == nil {
		t.ents = make([]entry, 0, 4)
	}
	t.ents = append(t.ents, entry{k, v})
	if t.indexed {
		t.addIndex(k, n)
	} else if n >= smallTable {
		t.reindex()
	}
	return t.size() - before
}

func (t *Table) compact() {
	kept := make([]entry, 0, max(4, len(t.ents)-t.dead+1))
	for _, e := range t.ents {
		if e.val != nil {
			kept = append(kept, e)
		}
	}
	t.ents, t.dead = kept, 0
	if t.indexed {
		t.reindex()
	}
}

func (t *Table) reindex() {
	t.strs, t.others = nil, nil
	t.indexed = len(t.ents) > smallTable
	if t.indexed {
		for i := range t.ents {
			t.addIndex(t.ents[i].key, i)
		}
	}
}

func (t *Table) addIndex(k Value, i int) {
	if s, ok := k.(string); ok {
		if t.strs == nil {
			t.strs = make(map[string]int32)
		}
		t.strs[s] = int32(i)
		return
	}
	if t.others == nil {
		t.others = make(map[Value]int32)
	}
	t.others[k] = int32(i)
}

// Len returns a border: n where t[n] is set and t[n+1] isn't.
func (t *Table) Len() int {
	n := len(t.arr)
	if n > 0 && t.arr[n-1] == nil {
		if b := t.border; b < n && (b == 0 || t.arr[b-1] != nil) && t.arr[b] == nil {
			return b
		}
		lo, hi := 0, n // arr[lo-1] is set (or lo is 0), arr[hi-1] is nil
		for hi-lo > 1 {
			if m := (lo + hi) / 2; t.arr[m-1] == nil {
				hi = m
			} else {
				lo = m
			}
		}
		t.border = lo
		return lo
	}
	if len(t.ents) == t.dead || t.getInt(int64(n)+1) == nil {
		return n
	}
	lo, hi := int64(n)+1, int64(n)+2
	for t.getInt(hi) != nil {
		lo = hi
		if hi > 1<<40 {
			return int(hi)
		}
		hi *= 2
	}
	for hi-lo > 1 {
		if m := (lo + hi) / 2; t.getInt(m) == nil {
			hi = m
		} else {
			lo = m
		}
	}
	return int(lo)
}

// Next returns the pair after key k, starting from nil. The bool is false at
// the end and when k isn't in the table.
func (t *Table) Next(k Value) (Value, Value, bool) {
	key, val, _ := t.next(normalize(k))
	return key, val, key != nil
}

// next returns a nil key at the end; ok is false when k isn't in the table.
func (t *Table) next(k Value) (Value, Value, bool) {
	c, ok := t.cursorAfter(k)
	if !ok {
		return nil, nil, false
	}
	key, val := c.next(t)
	return key, val, true
}

// cursor is a position in a traversal.
type cursor struct{ arr, ent int }

func (t *Table) cursorAfter(k Value) (cursor, bool) {
	if k == nil {
		return cursor{}, true
	}
	if f, ok := k.(float64); ok {
		if i, ok := floatToInt(f); ok {
			k = i
		} else if f != f {
			return cursor{}, false
		}
	}
	if i, ok := k.(int64); ok && uint64(i)-1 < uint64(len(t.arr)) {
		return cursor{arr: int(i)}, true
	}
	if !hashable(k) {
		return cursor{}, false
	}
	if i := t.find(k); i >= 0 {
		return cursor{len(t.arr), i + 1}, true
	}
	return cursor{}, false
}

func (c *cursor) next(t *Table) (Value, Value) {
	for c.arr < len(t.arr) {
		c.arr++
		if v := t.arr[c.arr-1]; v != nil {
			return int64(c.arr), v
		}
	}
	for c.ent < len(t.ents) {
		c.ent++
		if e := &t.ents[c.ent-1]; e.val != nil {
			return e.key, e.val
		}
	}
	return nil, nil
}
