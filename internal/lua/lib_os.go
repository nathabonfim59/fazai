package lua

import (
	"fmt"
	"math"
	"strings"
	"time"
)

var osLib = []builtin{{"clock", osClock}, {"date", osDate}, {"time", osTime}}

// osClock counts from the start of the State instead of the CPU time of fazai.
func osClock(c *Call) ([]Value, error) {
	return c.ret(time.Since(c.s.started).Seconds()), nil
}

func osTime(c *Call) ([]Value, error) {
	if c.Arg(0) == nil {
		return c.ret(time.Now().Unix()), nil
	}
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	fields := []struct {
		name string
		def  int64 // -1: required
		val  int64
	}{{"year", -1, 0}, {"month", -1, 0}, {"day", -1, 0}, {"hour", 12, 0}, {"min", 0, 0}, {"sec", 0, 0}}
	for i := range fields {
		f := &fields[i]
		v, err := c.s.index(t, f.name, nil)
		if err != nil {
			return nil, err
		}
		n, ok := toInt(v)
		switch {
		case ok:
		case v != nil:
			return nil, errf("field '%s' is not an integer", f.name)
		case f.def < 0:
			return nil, errf("field '%s' missing in date table", f.name)
		default:
			n = f.def
		}
		if n > math.MaxInt32 || n < math.MinInt32 {
			return nil, errf("field '%s' is out-of-bound", f.name)
		}
		f.val = n
	}
	at := time.Date(int(fields[0].val), time.Month(fields[1].val), int(fields[2].val),
		int(fields[3].val), int(fields[4].val), int(fields[5].val), 0, time.Local)
	if truthy(t.getStr("isdst")) && !at.IsDST() {
		at = at.Add(-time.Hour)
	}
	if t.meta == nil {
		if err := c.setDate(t, at); err != nil {
			return nil, err
		}
	}
	return c.ret(at.Unix()), nil
}

// setDate writes the fields of a date table.
func (c *Call) setDate(t *Table, at time.Time) error {
	for _, f := range []struct {
		name string
		val  Value
	}{
		{"year", int64(at.Year())}, {"month", int64(at.Month())}, {"day", int64(at.Day())},
		{"hour", int64(at.Hour())}, {"min", int64(at.Minute())}, {"sec", int64(at.Second())},
		{"yday", int64(at.YearDay())}, {"wday", int64(at.Weekday()) + 1}, {"isdst", at.IsDST()},
	} {
		if err := c.s.rawSet(t, f.name, f.val, nil); err != nil {
			return err
		}
	}
	return nil
}

func osDate(c *Call) ([]Value, error) {
	format, err := c.optString(0, "%c")
	if err != nil {
		return nil, err
	}
	at := time.Now()
	if c.Arg(1) != nil {
		n, err := c.Int(1)
		if err != nil {
			return nil, err
		}
		if n > 1<<55 || n < -1<<55 {
			return nil, errf("date result cannot be represented in this installation")
		}
		at = time.Unix(n, 0)
	}
	if strings.HasPrefix(format, "!") {
		format, at = format[1:], at.UTC()
	}
	if strings.HasPrefix(format, "*t") {
		t, err := c.s.newTable(0, 9)
		if err != nil {
			return nil, err
		}
		return c.ret(t), c.setDate(t, at)
	}
	out := &output{s: c.s}
	defer out.done()
	for {
		i := strings.IndexByte(format, '%')
		if i < 0 {
			if err := out.add(format); err != nil {
				return nil, err
			}
			break
		}
		if err := out.add(format[:i]); err != nil {
			return nil, err
		}
		format = format[i+1:]
		if err := c.s.tick(8); err != nil {
			return nil, err
		}
		text, n := dateField(at, format)
		if n == 0 {
			bad := format[:min(len(format), 1)]
			if bad == "E" || bad == "O" {
				bad = format[:min(len(format), 2)]
			}
			return nil, c.ArgError(0, fmt.Sprintf("invalid conversion specifier '%%%s'", bad))
		}
		if err := out.add(text); err != nil {
			return nil, err
		}
		format = format[n:]
	}
	res, err := out.string()
	return c.ret(res), err
}

// dateField formats one strftime conversion in the C locale and returns how
// much of f it took, or 0 when there is no such conversion.
func dateField(t time.Time, f string) (string, int) {
	if f == "" {
		return "", 0
	}
	if f[0] == 'E' || f[0] == 'O' {
		set := "cCxXyY"
		if f[0] == 'O' {
			set = "deHImMSuUVwWy"
		}
		if len(f) < 2 || strings.IndexByte(set, f[1]) < 0 {
			return "", 0
		}
		text, _ := dateField(t, f[1:])
		return text, 2
	}
	isoYear, isoWeek := t.ISOWeek()
	hour12 := (t.Hour()+11)%12 + 1
	two := func(n int) string { return fmt.Sprintf("%02d", n) }
	layout := map[byte]string{
		'a': "Mon", 'A': "Monday", 'b': "Jan", 'B': "January", 'c': "Mon Jan _2 15:04:05 2006",
		'D': "01/02/06", 'e': "_2", 'F': "2006-01-02", 'h': "Jan", 'p': "PM", 'r': "03:04:05 PM",
		'R': "15:04", 'T': "15:04:05", 'x': "01/02/06", 'X': "15:04:05", 'z': "-0700", 'Z': "MST",
	}
	if l, ok := layout[f[0]]; ok {
		if f[0] == 'Z' && t.Location() == time.UTC {
			return "GMT", 1
		}
		return t.Format(l), 1
	}
	switch f[0] {
	case 'C':
		return two(t.Year() / 100), 1
	case 'd':
		return two(t.Day()), 1
	case 'g':
		return two(isoYear % 100), 1
	case 'G':
		return fmt.Sprint(isoYear), 1
	case 'H':
		return two(t.Hour()), 1
	case 'I':
		return two(hour12), 1
	case 'j':
		return fmt.Sprintf("%03d", t.YearDay()), 1
	case 'm':
		return two(int(t.Month())), 1
	case 'M':
		return two(t.Minute()), 1
	case 'n':
		return "\n", 1
	case 'S':
		return two(t.Second()), 1
	case 't':
		return "\t", 1
	case 'u':
		return fmt.Sprint((int(t.Weekday())+6)%7 + 1), 1
	case 'U':
		return two((t.YearDay() + 6 - int(t.Weekday())) / 7), 1
	case 'V':
		return two(isoWeek), 1
	case 'w':
		return fmt.Sprint(int(t.Weekday())), 1
	case 'W':
		return two((t.YearDay() + 6 - (int(t.Weekday())+6)%7) / 7), 1
	case 'y':
		return two(((t.Year() % 100) + 100) % 100), 1
	case 'Y':
		return fmt.Sprint(t.Year()), 1
	case '%':
		return "%", 1
	}
	return "", 0
}
