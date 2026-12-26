//go:build linux

package settings

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/setup"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// buildShortcuts shows the bindings to copy: on Wayland the compositor has the shortcuts, so there
// is nothing here to choose. They are the Setup page's.
func (p *Page) buildShortcuts() *gtk.Box {
	keys := setup.CurrentKeymap()
	binds := newWrapped(strings.TrimSuffix(keys.Binds, "\n"), style.ClassMono, style.ClassSelectable)
	binds.SetSelectable(true)
	copied := newLabel(copybook.Text(copybook.SetupBindsCopied), style.ClassMeta)
	copied.SetVAlign(gtk.AlignCenter)
	copied.SetVisible(false)
	b := gtk.NewButtonWithLabel(copybook.Text(copybook.SetupBindsCopy))
	describe(b, copybook.Text(keys.Copy), copybook.Text(keys.Intro))
	b.ConnectClicked(func() {
		b.Clipboard().SetText(keys.Binds)
		copied.SetVisible(true)
		b.Announce(copybook.Text(copybook.SetupBindsCopied), gtk.AccessibleAnnouncementPriorityMedium)
	})
	p.root.ConnectUnmap(func() { copied.SetVisible(false) })

	actions := gtk.NewBox(gtk.OrientationHorizontal, style.LabelGap)
	actions.Append(b)
	actions.Append(copied)
	box := gtk.NewBox(gtk.OrientationVertical, style.Space8)
	box.Append(binds)
	box.Append(actions)
	return group(copybook.SettingsGroupShortcuts,
		stackedRow(icon.Pencil, keys.Title, keys.Intro, box))
}
