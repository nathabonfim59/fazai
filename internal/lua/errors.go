package lua

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Limits a script ran into. They end the whole Call: pcall can't catch them.
var (
	ErrSteps  = errors.New("the script ran for too long")
	ErrMemory = errors.New("the script used too much memory")
)

// Error is what a failed script returns. Error() reads "chunk:line: message".
// errors.Is finds ErrSteps, ErrMemory, the context's error, and any error that
// a GoFunc returned.
type Error struct {
	Value     Value // what error() was given
	Traceback string

	text  string // of a Value that isn't a string
	cause error
	fatal bool
	trace []traceEntry
}

type traceEntry struct {
	fn   *Function
	line int
}

const maxTrace = 20

func (e *Error) Error() string {
	if s, ok := e.Value.(string); ok {
		return s
	}
	if e.text != "" {
		return e.text
	}
	switch v := e.Value.(type) {
	case nil:
		return "nil"
	case int64, float64, bool:
		return rawString(v)
	}
	return fmt.Sprintf("(error object is a %s value)", typeName(e.Value))
}

func (e *Error) Unwrap() error { return e.cause }

// Fatal reports whether a limit or the context ended the script.
func (e *Error) Fatal() bool { return e.fatal }

func (e *Error) addTrace(f *frame) {
	if len(e.trace) < maxTrace {
		e.trace = append(e.trace, traceEntry{f.fn, f.line()})
	}
}

// line is where the frame last called or failed, or else where its function starts.
func (f *frame) line() int {
	switch {
	case f.site != nil:
		return f.site.line
	case f.fn.proto != nil:
		return f.fn.proto.line
	}
	return 0
}

// finish turns the recorded trace into text once the error leaves Lua, and
// again if it went back in and further up.
func (e *Error) finish() {
	if len(e.trace) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("stack traceback:")
	for _, t := range e.trace {
		p := t.fn.proto
		switch {
		case p == nil:
			fmt.Fprintf(&b, "\n\t[Go]: in function '%s'", t.fn.name)
		case p.main:
			fmt.Fprintf(&b, "\n\t%s:%d: in main chunk", p.chunk, t.line)
		case p.name != "":
			fmt.Fprintf(&b, "\n\t%s:%d: in function '%s'", p.chunk, t.line, p.name)
		default:
			fmt.Fprintf(&b, "\n\t%s:%d: in function <%s:%d>", p.chunk, t.line, p.chunk, p.line)
		}
	}
	if len(e.trace) == maxTrace {
		b.WriteString("\n\t…")
	}
	e.Traceback = b.String()
}

// fatalError makes the error that ends the running Call and keeps it, so
// nothing can go on after it.
func (s *State) fatalError(cause error) error {
	if s.fatal == nil {
		msg := cause.Error()
		switch {
		case errors.Is(cause, context.DeadlineExceeded):
			msg = "the script ran out of time"
		case errors.Is(cause, context.Canceled):
			msg = "the script was cancelled"
		}
		s.fatal = &Error{Value: s.where(0) + msg, cause: cause, fatal: true}
	}
	s.fuel = -1
	return s.fatal
}

func isFatal(err error) bool {
	e, ok := err.(*Error)
	return ok && e.fatal
}

// where is the "chunk:line: " of a running function; 0 is the innermost. It
// is empty for Go functions.
func (s *State) where(level int) string {
	i := s.depth - 1 - level
	if i < 0 || level < 0 {
		return ""
	}
	f := s.frames[i]
	if f.fn == nil || f.fn.proto == nil {
		return ""
	}
	return fmt.Sprintf("%s:%d: ", f.fn.proto.chunk, f.line())
}

// fail makes an error at an operation of the running Lua function, or, with
// no site, inside a Go function.
func (s *State) fail(st *site, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if s.depth > 0 && st != nil {
		s.frames[s.depth-1].site = st
	}
	return &Error{Value: s.where(0) + msg}
}

// goError turns what a GoFunc returned into an *Error.
func (s *State) goError(err error) error {
	if e, ok := err.(*Error); ok {
		return e
	}
	var inner *Error
	if errors.As(err, &inner) && inner.fatal {
		return inner
	}
	return &Error{Value: s.where(1) + err.Error(), cause: err}
}

// errf is a plain error; the call that returns it adds the position.
func errf(format string, args ...any) error { return fmt.Errorf(format, args...) }
