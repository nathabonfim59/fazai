package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
	"weak"

	"github.com/nathabonfim59/fazai/internal/lua"
)

const (
	maxJSONDepth = 100
	// maxJSONValues bounds what a few bytes of JSON can turn into: "[[],[],…" costs far more
	// memory as tables than as text.
	maxJSONValues = 300_000
)

// codec turns Lua values into JSON and back. null is the value of fazai.json.null; arrays
// remembers, without keeping them alive, the tables that are lists even when empty.
type codec struct {
	null *lua.Table

	mu     sync.Mutex
	arrays map[weak.Pointer[lua.Table]]struct{}
}

func newCodec() *codec {
	return &codec{null: lua.NewTable(), arrays: map[weak.Pointer[lua.Table]]struct{}{}}
}

func (c *codec) markArray(t *lua.Table) {
	p := weak.Make(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.arrays[p]; ok {
		return
	}
	c.arrays[p] = struct{}{}
	runtime.AddCleanup(t, func(p weak.Pointer[lua.Table]) {
		c.mu.Lock()
		delete(c.arrays, p)
		c.mu.Unlock()
	}, p)
}

func (c *codec) isArray(t *lua.Table) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.arrays[weak.Make(t)]
	return ok
}

// encode writes v as JSON of at most max bytes.
func (c *codec) encode(v lua.Value, max int) ([]byte, error) {
	var b bytes.Buffer
	if err := c.write(&b, v, 0, max); err != nil {
		return nil, fmt.Errorf("json: %w", err)
	}
	return b.Bytes(), nil
}

func (c *codec) write(b *bytes.Buffer, v lua.Value, depth, max int) error {
	if b.Len() > max {
		return fmt.Errorf("the result is larger than %d KB", max>>10)
	}
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("a number is not finite")
		}
		n, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b.Write(n)
	case string:
		return writeString(b, v, max)
	case *lua.Table:
		if v == c.null {
			b.WriteString("null")
			return nil
		}
		if depth >= maxJSONDepth {
			return errors.New("the table is nested too deeply, or contains itself")
		}
		return c.writeTable(b, v, depth+1, max)
	default:
		return errors.New("a function can't be written")
	}
	return nil
}

func writeString(b *bytes.Buffer, s string, max int) error {
	if !utf8.ValidString(s) {
		return errors.New("a string is not valid UTF-8 text")
	}
	if b.Len()+len(s) > max {
		return fmt.Errorf("the result is larger than %d KB", max>>10)
	}
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	b.Truncate(b.Len() - 1) // Encode's newline
	return nil
}

func (c *codec) writeTable(b *bytes.Buffer, t *lua.Table, depth, max int) error {
	var names []string
	ints := 0
	for k, _, ok := t.Next(nil); ok; k, _, ok = t.Next(k) {
		switch k := k.(type) {
		case string:
			names = append(names, k)
		case int64:
			ints++
		default:
			return errors.New("a table has a key that is neither text nor a list position")
		}
	}
	switch {
	case ints > 0 && len(names) > 0:
		return errors.New("a table has both list items and named fields")
	case ints > 0 || len(names) == 0 && c.isArray(t):
		b.WriteByte('[')
		for i := 1; i <= ints; i++ {
			v := t.Get(int64(i))
			if v == nil {
				return errors.New("a list has holes; use fazai.json.null for an empty place")
			}
			if i > 1 {
				b.WriteByte(',')
			}
			if err := c.write(b, v, depth, max); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	}
	slices.Sort(names)
	b.WriteByte('{')
	for i, n := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := writeString(b, n, max); err != nil {
			return err
		}
		b.WriteByte(':')
		if err := c.write(b, t.Get(n), depth, max); err != nil {
			return err
		}
	}
	b.WriteByte('}')
	return nil
}

// decode reads one JSON value. null becomes fazai.json.null, since a table can't hold nil.
func (c *codec) decode(data []byte) (lua.Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	left := maxJSONValues
	v, err := c.read(dec, 0, &left)
	if err == nil {
		if _, terr := dec.Token(); terr != io.EOF {
			err = errors.New("there is something after the value")
		}
	}
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = errors.New("it ends too early")
		}
		return nil, fmt.Errorf("json: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	return v, nil
}

func (c *codec) read(dec *json.Decoder, depth int, left *int) (lua.Value, error) {
	if *left--; *left < 0 {
		return nil, fmt.Errorf("it has more than %d values", maxJSONValues)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok := tok.(type) {
	case nil:
		return c.null, nil
	case bool, string:
		return tok, nil
	case json.Number:
		return luaNumber(tok)
	case json.Delim:
		if depth >= maxJSONDepth {
			return nil, errors.New("it is nested too deeply")
		}
		t := lua.NewTable()
		if tok == '[' {
			if !dec.More() {
				c.markArray(t) // a list with items is recognized by its keys
			}
			for i := int64(1); dec.More(); i++ {
				v, err := c.read(dec, depth+1, left)
				if err != nil {
					return nil, err
				}
				if err := t.Set(i, v); err != nil {
					return nil, err
				}
			}
		} else {
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := c.read(dec, depth+1, left)
				if err != nil {
					return nil, err
				}
				if err := t.Set(k.(string), v); err != nil {
					return nil, err
				}
			}
		}
		_, err := dec.Token() // the closing bracket
		return t, err
	}
	return nil, errors.New("unexpected value")
}

func luaNumber(n json.Number) (lua.Value, error) {
	if i, err := strconv.ParseInt(string(n), 10, 64); err == nil {
		return i, nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil, fmt.Errorf("the number %s is too large", clip(string(n), 40))
	}
	return f, nil
}
