//go:build linux

package plugins

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// optionBox is the part of an opened row that is used: the plugin's settings and its folders. It
// is built the first time the row opens.
type optionBox struct {
	page *Page
	id   string

	box, settings, folderPart *gtk.Box
	rows                      []*settingRow
	folders                   *pathBox
}

func newOptionBox(p *Page, id string) *optionBox {
	b := &optionBox{page: p, id: id}
	b.settings = part(copybook.PluginsSettings, style.Space12)
	b.folderPart = part(copybook.PluginsFolders, style.Space4)
	b.folders = newPathBox(p, pathActions{
		add: func(paths []string) {
			p.alter(id, addFolderID, p.model.addFolders(id, paths), func(c core.Plugins) error { return addFolders(c, id, paths) })
		},
		flip:   b.flipFolder,
		remove: func(line string) { b.flipFolder(line, false) },
		unfold: b.unfold(addFolderID),
	})
	b.folderPart.Append(b.folders.box)
	b.box = gtk.NewBox(gtk.OrientationVertical, style.Space16)
	b.box.Append(b.settings)
	b.box.Append(b.folderPart)
	return b
}

// part is a titled group inside an opened row.
func part(title copybook.Key, gap int) *gtk.Box {
	l := label(copybook.Text(title), style.ClassStrong)
	l.AddCSSClass(style.ClassMuted)
	b := gtk.NewBox(gtk.OrientationVertical, gap)
	b.Append(l)
	return b
}

func (b *optionBox) unfold(opt string) func(bool) {
	return func(gone bool) {
		b.page.model.unfold(b.id, opt, gone)
		b.page.show()
	}
}

func (b *optionBox) flipFolder(line string, on bool) {
	e := b.page.model.find(b.id)
	if e == nil {
		return
	}
	for _, f := range e.info.Folders {
		if folderID(f) == line {
			b.page.alter(b.id, line, b.page.model.folder(b.id, f, on),
				func(c core.Plugins) error { return c.SetFolder(b.id, f.Path, on, f.Write) })
			return
		}
	}
}

func (b *optionBox) show(v optionsView) {
	b.settings.SetVisible(len(v.settings) > 0)
	b.folderPart.SetVisible(v.hasFolders)
	b.box.SetVisible(len(v.settings) > 0 || v.hasFolders)
	if v.hasFolders {
		b.folders.show(v.folders)
	}
	// Built again only when the plugin itself declares something else.
	if !slices.EqualFunc(b.rows, v.settings, func(r *settingRow, s settingView) bool { return r.key == s.key && r.shape == s.shape }) {
		held := ""
		for _, r := range b.rows {
			if holdsFocus(r.root) {
				held = r.key
			}
			b.settings.Remove(r.root)
		}
		b.rows = nil
		for _, s := range v.settings {
			r := b.newRow(s)
			b.settings.Append(r.root)
			b.rows = append(b.rows, r)
			if s.key == held {
				defer r.focus()
			}
		}
	}
	for i, s := range v.settings {
		b.rows[i].show(s)
	}
}

// settingRow is one setting: its label and hint, its control, and why the last change failed.
type settingRow struct {
	key   string
	shape shape

	root    *gtk.Box
	control control // nil for a list of paths
	paths   *pathBox
	reset   *gtk.Button
	failure *gtk.Label
}

func (b *optionBox) newRow(v settingView) *settingRow {
	p, id, key := b.page, b.id, v.key
	r := &settingRow{key: key, shape: v.shape}
	change := func(value any) {
		p.alter(id, settingID(key), p.model.set(id, key, value), func(c core.Plugins) error { return c.SetSetting(id, key, value) })
	}
	refused := func(why string) {
		p.model.refuse(id, settingID(key), why)
		p.show()
	}

	var beside, below gtk.Widgetter
	if v.shape.kind == core.SettingPaths {
		edit := func(c pathEdit) {
			p.alter(id, settingID(key), p.model.edit(id, key, c), func(h core.Plugins) error { return editPaths(h, id, key, c) })
		}
		r.paths = newPathBox(p, pathActions{
			add:    func(paths []string) { edit(pathEdit{add: paths}) },
			remove: func(line string) { edit(pathEdit{remove: line}) },
			unfold: b.unfold(settingID(key)),
		})
		below = r.paths.box
	} else {
		r.control, beside = newControl(v.shape, change, refused)
	}

	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	name := wrapped(v.shape.label, style.ClassRowTitle)
	text.Append(name)
	if v.shape.hint != "" {
		text.Append(wrapped(v.shape.hint, style.ClassDescription))
	}
	r.reset = gtk.NewButtonWithLabel(copybook.Text(copybook.PluginsReset))
	r.reset.AddCSSClass(style.ClassQuiet)
	r.reset.SetVAlign(gtk.AlignCenter)
	accessibleLabel(r.reset, copybook.PluginsA11yReset(v.shape.label))
	r.reset.ConnectClicked(func() {
		r.focus() // Reset is about to go away
		change(nil)
	})
	line := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	line.Append(text)
	line.Append(r.reset)
	if beside != nil {
		line.Append(beside)
	}
	r.failure = failureLabel()
	r.root = gtk.NewBox(gtk.OrientationVertical, style.Space4)
	r.root.Append(line)
	if below != nil {
		r.root.Append(below)
	}
	r.root.Append(r.failure)
	if r.control != nil {
		r.control.name(v.shape.label, v.shape.hint)
	}
	return r
}

func (r *settingRow) focus() {
	if r.control != nil {
		r.control.focus()
	} else if r.paths != nil {
		r.paths.focusAdd()
	}
}

func (r *settingRow) show(v settingView) {
	if r.reset.Visible() != v.changed {
		r.reset.SetVisible(v.changed)
	}
	setOptional(r.failure, v.failure)
	if r.paths != nil {
		r.paths.show(v.pathsView())
	} else if r.control != nil {
		r.control.set(v.value)
	}
}
