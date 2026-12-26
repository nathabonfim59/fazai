package lua

import "unsafe"

const (
	defaultSteps  = 50_000_000
	defaultMemory = 64 << 20
	defaultDepth  = 200
	maxDepth      = 1000
	fuelSlice     = 4096 // steps between looks at the context
	stringBytes   = 16
	longString    = 64 // strings from here on are counted once, however often they are referenced
	copyPerStep   = 32 // bytes of text handled for one step
)

// tick spends n steps. Every loop, call and bulk operation goes through it.
func (s *State) tick(n int64) error {
	s.fuel -= n
	if s.fuel >= 0 {
		return nil
	}
	return s.refuel()
}

// refuel settles the steps used and checks everything that can stop a script.
func (s *State) refuel() error {
	if s.fatal != nil {
		return s.fatal
	}
	s.steps -= s.granted - s.fuel
	s.fuel, s.granted = 0, 0
	if s.ctx != nil {
		if err := s.ctx.Err(); err != nil {
			return s.fatalError(err)
		}
	}
	if s.steps < 0 {
		return s.fatalError(ErrSteps)
	}
	s.granted = min(fuelSlice, s.steps)
	s.fuel = s.granted
	return nil
}

// work spends steps for handling n bytes.
func (s *State) work(n int) error { return s.tick(int64(n) / copyPerStep) }

// alloc accounts for n bytes about to be allocated, and the time to fill them.
func (s *State) alloc(n int64) error {
	if n > s.maxMemory {
		return s.fatalError(ErrMemory)
	}
	s.memory -= n
	s.fuel -= n / copyPerStep
	if s.memory >= 0 && s.fuel >= 0 {
		return nil
	}
	return s.allocSlow(n)
}

func (s *State) allocString(n int) error { return s.alloc(int64(n) + stringBytes) }

func (s *State) allocSlow(n int64) error {
	if s.memory < 0 {
		if s.fatal != nil {
			return s.fatal
		}
		// The budget covers live memory, so look at what is still in use.
		live := s.measure()
		if live+n > s.maxMemory {
			return s.fatalError(ErrMemory)
		}
		// The slack keeps a script that lives near the limit from measuring all the time.
		s.memory = max(s.maxMemory-live-n, s.maxMemory/8)
	}
	return s.tick(0)
}

// measure walks everything reachable and returns its approximate size.
func (s *State) measure() int64 {
	s.epoch++
	m := &marker{epoch: s.epoch}
	for _, v := range s.stack[:s.top] {
		m.add(v)
	}
	for _, f := range s.frames[:s.depth] {
		for _, v := range f.ret {
			m.add(v)
		}
	}
	m.add(s.globals)
	m.add(s.loaded)
	m.add(s.stringMeta)
	m.drain()
	s.fuel -= m.visited / 4
	return m.bytes + s.pinned + int64(cap(s.stack)-minStack)*16
}

type marker struct {
	epoch   uint32
	bytes   int64
	visited int64
	todo    []any
	strings map[*byte]struct{}
}

func (m *marker) add(v Value) {
	m.visited++
	switch x := v.(type) {
	case string:
		m.addString(x)
	case *Table:
		if x != nil && x.mark != m.epoch {
			x.mark = m.epoch
			m.todo = append(m.todo, x)
		}
	case *Function:
		if x.mark != m.epoch {
			x.mark = m.epoch
			m.todo = append(m.todo, x)
		}
	case *cell:
		m.addCell(x)
	}
}

func (m *marker) addCell(c *cell) {
	if c != nil && c.mark != m.epoch {
		c.mark = m.epoch
		m.bytes += 48
		m.add(c.v)
	}
}

func (m *marker) addString(s string) {
	if len(s) >= longString {
		p := unsafe.StringData(s)
		if _, seen := m.strings[p]; seen {
			return
		}
		if m.strings == nil {
			m.strings = map[*byte]struct{}{}
		}
		m.strings[p] = struct{}{}
	}
	m.bytes += int64(len(s)) + stringBytes
}

func (m *marker) drain() {
	for len(m.todo) > 0 {
		v := m.todo[len(m.todo)-1]
		m.todo = m.todo[:len(m.todo)-1]
		switch x := v.(type) {
		case *Table:
			m.bytes += x.size()
			for _, v := range x.arr {
				m.add(v)
			}
			for i := range x.ents {
				m.add(x.ents[i].key)
				m.add(x.ents[i].val)
			}
			if x.meta != nil {
				m.add(x.meta)
			}
		case *Function:
			m.bytes += functionBytes + int64(len(x.cells))*8
			for _, c := range x.cells {
				m.addCell(c)
			}
		}
	}
}

const functionBytes = 112

// adopt accounts for tables the host built, the first time a script gets them.
func (s *State) adopt(v Value) error {
	todo := []Value{v}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		t, ok := v.(*Table)
		if !ok {
			if str, ok := v.(string); ok {
				if err := s.allocString(len(str)); err != nil {
					return err
				}
			}
			continue
		}
		if t.owned {
			continue
		}
		t.owned = true
		if err := s.alloc(t.size()); err != nil {
			return err
		}
		todo = append(todo, t.arr...)
		for i := range t.ents {
			todo = append(todo, t.ents[i].key, t.ents[i].val)
		}
	}
	return nil
}
