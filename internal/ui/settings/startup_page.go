//go:build linux

package settings

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/autostart"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// startupGroup is the switch that starts fazai at login. It is no draft: see Startup.
type startupGroup struct {
	*Startup
	toggle  *gtk.Switch
	note    *gtk.Label
	syncing bool
	watched bool // the window tells when the user comes back to it
}

// ShowStartup adds the switch for h to the page, before the link to Setup. Call it once, before
// the page shows.
func (p *Page) ShowStartup(h autostart.Host) {
	g := &startupGroup{toggle: gtk.NewSwitch(), note: newWrapped("", style.ClassDescription)}
	g.Startup = NewStartup(h, p.post, g.render)
	p.startup = g
	g.toggle.SetVAlign(gtk.AlignCenter)
	describe(g.toggle, copybook.Text(copybook.StartupSwitch), copybook.Text(copybook.StartupSwitchHint))
	g.toggle.NotifyProperty("active", func() {
		if !g.syncing {
			g.Set(g.toggle.Active())
			g.render()
		}
	})
	g.note.AddCSSClass(style.ClassWarn)
	text := rowText(copybook.StartupSwitch, copybook.StartupSwitchHint)
	text.Append(g.note)
	row := gtk.NewBox(gtk.OrientationHorizontal, style.Space16)
	row.AddCSSClass(style.ClassRow)
	line := withIcon(icon.Bolt, text)
	line.SetHExpand(true)
	row.Append(line)
	row.Append(g.toggle)
	p.content.InsertChildAfter(group(copybook.SetupStartupTitle, row), p.setupCard.PrevSibling())
	g.render()

	// systemctl may have changed it while the user was elsewhere.
	p.root.ConnectMap(func() {
		root := p.root.Root()
		if root == nil || g.watched {
			return
		}
		if w, ok := root.Cast().(interface {
			IsActive() bool
			NotifyProperty(string, func()) coreglib.SignalHandle
		}); ok {
			g.watched = true
			w.NotifyProperty("is-active", func() {
				if w.IsActive() && p.root.Mapped() && !p.st.closed {
					g.Look()
				}
			})
		}
	})
}

func (g *startupGroup) render() {
	v := g.View()
	g.syncing = true
	g.toggle.SetActive(v.On)
	g.syncing = false
	g.toggle.SetSensitive(v.Enabled)
	g.note.SetText(v.Note)
	g.note.SetVisible(v.Note != "")
}
