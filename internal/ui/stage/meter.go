//go:build linux

package stage

import (
	"strconv"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const pulseMS = 33

// meter is a progress bar with its name and amount above it when it has a name.
type meter struct {
	root    *gtk.Box
	name    *gtk.Label
	amount  *gtk.Label
	bar     *gtk.ProgressBar
	reduced func() bool

	unknown bool // the amount: the bar moves for as long as it can be seen
	tick    coreglib.SourceHandle
}

func newMeter(reduced func() bool) *meter {
	m := &meter{reduced: reduced}
	m.name = plain("", style.StageText)
	m.name.SetHExpand(true)
	cut(m.name, 1)
	m.amount = plain("", style.StageQuiet, style.ClassTabular)
	head := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	head.Append(m.name)
	head.Append(m.amount)
	m.bar = gtk.NewProgressBar()
	m.bar.AddCSSClass(style.StageMeter)
	m.bar.SetPulseStep(0.02)
	m.root = gtk.NewBox(gtk.OrientationVertical, style.Space8)
	m.root.Append(head)
	m.root.Append(m.bar)
	m.name.NotifyProperty("visible", func() { head.SetVisible(m.name.Visible()) })
	head.SetVisible(false)
	m.name.SetVisible(false)
	m.bar.ConnectMap(m.sync)
	m.bar.ConnectUnmap(m.stop)
	return m
}

// set shows v, 0 to 1, or an amount nobody knows yet when it is below 0.
func (m *meter) set(v float64) {
	if m.unknown = v < 0; m.unknown {
		m.amount.SetVisible(false)
		m.bar.Pulse()
		m.sync()
		return
	}
	m.stop()
	m.bar.SetFraction(v)
	setText(m.amount, strconv.Itoa(int(v*100+0.5))+"%")
	m.amount.SetVisible(true)
}

func (m *meter) sync() {
	if !m.unknown || m.tick != 0 || !m.bar.Mapped() {
		return
	}
	m.tick = coreglib.TimeoutAdd(pulseMS, func() bool {
		if !m.reduced() {
			m.bar.Pulse()
		}
		return true
	})
}

func (m *meter) stop() {
	if m.tick != 0 {
		coreglib.SourceRemove(m.tick)
		m.tick = 0
	}
}
