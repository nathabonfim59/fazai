package lua

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"
)

// Options sets what a State may use. Zero values mean the defaults.
type Options struct {
	MaxSteps  int64                                     // per Call from Go; 0 = 50 million
	MaxMemory int64                                     // approximate live bytes; 0 = 64 MiB
	MaxDepth  int                                       // nested calls; 0 = 200, 1000 at most
	Print     func(string)                              // one line, without its newline; nil drops it
	Require   func(name string) (src string, err error) // nil: require is an error
}

// State is one isolated Lua world. Only one goroutine may use it at a time.
type State struct {
	opts       Options
	globals    *Table
	loaded     *Table // what require returned, by name
	stringMeta *Table
	next       *Function
	ipairs     *Function
	codes      [2]*Function // utf8.codes, strict and lax
	loading    *Table       // stands for a module whose file is still running

	stack  []Value
	top    int
	frames []*frame
	depth  int

	ctx       context.Context
	running   bool
	fatal     *Error
	maxSteps  int64
	steps     int64 // left, not counting what fuel holds
	fuel      int64
	granted   int64
	maxMemory int64
	memory    int64 // left until live memory is measured again
	pinned    int64 // bytes that Go code holds for the script
	epoch     uint32
	maxDepth  int

	rng     xoshiro
	started time.Time
}

const (
	minStack = 256
	maxStack = 1_000_000 // values, over all the running functions
)

// New makes a State with the standard library loaded.
func New(o Options) *State {
	s := &State{
		opts: o, globals: NewTable(), loaded: NewTable(),
		stack:    make([]Value, minStack),
		maxSteps: o.MaxSteps, maxMemory: o.MaxMemory, maxDepth: o.MaxDepth,
		started: time.Now(),
	}
	if s.maxSteps <= 0 {
		s.maxSteps = defaultSteps
	}
	if s.maxMemory <= 0 {
		s.maxMemory = defaultMemory
	}
	if s.maxDepth <= 0 {
		s.maxDepth = defaultDepth
	}
	s.maxDepth = min(s.maxDepth, maxDepth)
	s.memory = s.maxMemory
	s.rng.seed(rand.Uint64(), rand.Uint64())
	s.openLibs()
	return s
}

// SetGlobal sets a global variable.
func (s *State) SetGlobal(name string, v Value) { _ = s.globals.Set(name, v) }

// Global reads a global variable.
func (s *State) Global(name string) Value { return s.globals.Get(name) }

// Load compiles src and returns it as a function. Nothing runs yet. chunk
// names the source in messages.
func (s *State) Load(chunk, src string) (fn *Function, err error) {
	defer func() {
		if r := recover(); r != nil { // a bug here, never expected
			fn, err = nil, &Error{Value: fmt.Sprintf("%s: internal error: %v", chunk, r)}
		}
	}()
	chunk = clip(chunk, 200)
	def, perr := parse(chunk, src)
	if perr != nil {
		return nil, perr
	}
	return &Function{name: chunk, proto: compile(chunk, def)}, nil
}

// Call runs fn within the State's limits. The error is an *Error.
func (s *State) Call(ctx context.Context, fn Value, args ...Value) (rets []Value, err error) {
	if s.running {
		// Called from inside a GoFunc: the limits of the outer Call go on.
		return s.invoke(fn, args)
	}
	s.running, s.ctx = true, ctx
	s.fatal = nil
	s.steps, s.fuel, s.granted = s.maxSteps, 0, 0
	defer func() {
		if r := recover(); r != nil { // a bug here or in a GoFunc
			rets, err = nil, &Error{Value: fmt.Sprintf("internal error: %v", r), cause: fmt.Errorf("panic: %v", r)}
		}
		s.reset()
	}()
	if err := s.refuel(); err != nil {
		return nil, err
	}
	return s.invoke(fn, args)
}

// reset leaves nothing of a finished Call behind.
func (s *State) reset() {
	clear(s.stack[:s.top])
	s.top, s.depth, s.pinned = 0, 0, 0
	if len(s.stack) > 1<<14 {
		s.stack = make([]Value, minStack)
	}
	for _, f := range s.frames {
		*f = frame{s: s}
	}
	s.running, s.ctx, s.fatal = false, nil, nil
}

// invoke calls a value for Go code: results are copied and errors finished.
func (s *State) invoke(fn Value, args []Value) ([]Value, error) {
	base := s.top
	err := s.push(normalize(fn))
	for _, a := range args {
		if err != nil {
			break
		}
		a = normalize(a)
		if err = s.adopt(a); err == nil {
			err = s.push(a)
		}
	}
	var rets []Value
	if err == nil {
		rets, err = s.callAt(base, nil)
	}
	if err != nil {
		s.popTo(base)
		return nil, s.export(err)
	}
	return append([]Value(nil), rets...), nil
}

// export completes an error for Go code.
func (s *State) export(err error) error {
	e, ok := err.(*Error)
	if !ok {
		e = &Error{Value: err.Error(), cause: err}
	}
	if t, ok := e.Value.(*Table); ok && e.text == "" && t.meta != nil && !e.fatal {
		if text, err := s.tostring(t); err == nil {
			e.text = text
		}
	}
	e.finish()
	return e
}
