//go:build linux

package setup

import (
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// marks is the shape and the color class of each kind. The shapes alone tell them apart.
var marks = map[markKind]struct {
	icon  icon.Icon
	class string
}{
	markOK:        {icon.Done, style.ClassOK},
	markFailed:    {icon.Failed, style.ClassBad},
	markOptional:  {icon.Warn, style.ClassWarn},
	markUnchecked: {icon.Pending, style.ClassIcon},
}

// mark is a status mark: a check, an exclamation in a circle or a triangle, or a small ring.
type mark struct {
	area *icon.Widget
	kind markKind
}

func newMark() *mark {
	m := marks[markOK]
	return &mark{area: icon.New(m.icon, style.IconSize, m.class)}
}

// set changes the shape, its color and accessible name from what the page showed before.
func (m *mark) set(oldName string, k markKind, name string) {
	if oldName != name {
		m.area.SetName(name)
	}
	if k == m.kind {
		return
	}
	m.area.RemoveCSSClass(marks[m.kind].class)
	m.area.AddCSSClass(marks[k].class)
	m.area.Set(marks[k].icon)
	m.kind = k
}
