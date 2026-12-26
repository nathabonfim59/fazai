//go:build linux

package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/gerror"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Pick is what a chooser is opened for.
type Pick struct {
	Files bool // files, else folders
	Write bool // the plugin may then change and delete them too
}

// Chooser lets the user pick paths, starting on the GTK thread and calling done there once: with
// no paths when the user picked none, or an error when no chooser can be shown.
type Chooser func(parent *gtk.Window, what Pick, done func(paths []string, err error))

// DesktopChooser is the desktop's own file dialog.
func DesktopChooser(parent *gtk.Window, what Pick, done func([]string, error)) {
	d := gtk.NewFileDialog()
	d.SetModal(true)
	title := copybook.PluginsPickReadable
	if what.Write {
		title = copybook.PluginsPickWritable
	}
	d.SetTitle(copybook.Text(title))
	d.SetAcceptLabel(copybook.Text(copybook.PluginsAdd))
	finish := func(files *gio.ListModel, err error) {
		if err != nil {
			var g *gerror.GError
			if errors.As(err, &g) && (g.ErrorCode() == int(gtk.DialogErrorDismissed) || g.ErrorCode() == int(gtk.DialogErrorCancelled)) {
				err = nil
			}
			done(nil, err)
			return
		}
		var paths []string
		for i := range files.NItems() {
			if f, ok := files.Item(i).Cast().(gio.Filer); ok && f.Path() != "" {
				paths = append(paths, shorten(f.Path()))
			}
		}
		done(paths, nil)
	}
	if what.Files {
		d.OpenMultiple(context.Background(), parent, func(r gio.AsyncResulter) { finish(d.OpenMultipleFinish(r)) })
	} else {
		d.SelectMultipleFolders(context.Background(), parent, func(r gio.AsyncResulter) { finish(d.SelectMultipleFoldersFinish(r)) })
	}
}

// shorten writes a path as people do, with ~ for their own folder.
func shorten(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "/" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, filepath.Clean(home)+"/"); ok {
		return "~/" + rest
	}
	return path
}

// pathActions is what a pathBox does with the user's presses.
type pathActions struct {
	add    func(paths []string)
	flip   func(line string, on bool) // of a line with a switch
	remove func(line string)
	unfold func(gone bool) // open or close a fold
}

// pathBox is a list of paths with a switch or Remove each, and a way to add more.
type pathBox struct {
	page *Page
	do   pathActions
	v    pathsView

	box          *gtk.Box
	about, empty *gtk.Label
	lines, gone  *pathLines
	all          *gtk.Button // shows the rest of a long list
	missing      *gtk.Button // shows the paths that aren't on this computer
	missingText  *gtk.Label
	closed, open *icon.Widget
	add          *gtk.Button
	choosing     bool
	manual       *gtk.Box // the entry, once a chooser didn't open
	path         *gtk.Entry
	failure      *gtk.Label
}

// pathLines is some of the lines, one row each.
type pathLines struct {
	of    *pathBox
	box   *gtk.Box
	byID  map[string]*pathRow
	order []string
}

func newPathLines(b *pathBox) *pathLines {
	return &pathLines{of: b, box: gtk.NewBox(gtk.OrientationVertical, style.Space4), byID: make(map[string]*pathRow)}
}

type pathRow struct {
	root          *gtk.Box
	shown         pathLine
	path          *gtk.Label
	note, failure *gtk.Label
	use           *toggle
	remove        *gtk.Button
}

func newPathBox(p *Page, do pathActions) *pathBox {
	b := &pathBox{page: p, do: do}
	b.lines, b.gone = newPathLines(b), newPathLines(b)
	b.all = gtk.NewButtonWithLabel("")
	b.all.ConnectClicked(func() { do.unfold(false) })
	b.missing = gtk.NewButton()
	b.missing.ConnectClicked(func() { do.unfold(true) })
	for _, fold := range []*gtk.Button{b.all, b.missing} {
		fold.AddCSSClass(style.ClassQuiet)
		fold.SetHAlign(gtk.AlignStart)
	}
	b.closed = icon.New(icon.Right, style.IconSize)
	b.open = icon.New(icon.Down, style.IconSize)
	b.missingText = gtk.NewLabel("")
	line := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	line.Append(b.closed)
	line.Append(b.open)
	line.Append(b.missingText)
	b.missing.SetChild(line)
	b.about = wrapped("", style.ClassDescription)
	b.empty = label("", style.ClassDescription)
	b.failure = failureLabel()
	b.add = gtk.NewButtonWithLabel("")
	b.add.SetHAlign(gtk.AlignStart)
	b.add.ConnectClicked(b.choose)

	b.path = gtk.NewEntry()
	b.path.SetHExpand(true)
	b.path.SetPlaceholderText(copybook.Text(copybook.PluginsPathExample))
	accessibleLabel(b.path, copybook.Text(copybook.PluginsPath))
	b.path.ConnectActivate(b.typed)
	ok := gtk.NewButtonWithLabel(copybook.Text(copybook.PluginsAdd))
	ok.ConnectClicked(b.typed)
	typing := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	typing.Append(b.path)
	typing.Append(ok)
	b.manual = gtk.NewBox(gtk.OrientationVertical, style.Space4)
	b.manual.Append(wrapped(copybook.Text(copybook.PluginsChooserMissing), style.ClassDescription))
	b.manual.Append(typing)
	b.manual.SetVisible(false)

	b.box = gtk.NewBox(gtk.OrientationVertical, style.Space8)
	for _, w := range []gtk.Widgetter{b.about, b.empty, b.lines.box, b.all, b.missing, b.gone.box, b.add, b.manual, b.failure} {
		b.box.Append(w)
	}
	return b
}

func (b *pathBox) choose() {
	if b.choosing { // one at a time; an insensitive button would lose the focus
		return
	}
	b.choosing = true
	parent := b.page.window()
	b.page.choose(parent, Pick{Files: b.v.files, Write: b.v.write}, func(paths []string, err error) {
		if b.page.closed {
			return
		}
		b.choosing = false
		if err != nil {
			b.add.SetVisible(false)
			b.manual.SetVisible(true)
			b.path.GrabFocus()
			return
		}
		if len(paths) > 0 {
			b.do.add(paths)
		}
	})
}

func (b *pathBox) typed() {
	if path := strings.TrimSpace(b.path.Text()); path != "" {
		b.path.SetText("")
		b.do.add([]string{path})
	}
}

func (b *pathBox) show(v pathsView) {
	b.v = v
	setOptional(b.about, v.about)
	setClass(b.about, style.ClassWarn, v.warn)
	none, add := copybook.PluginsNoFolders, copybook.PluginsAddFolder
	if v.files {
		none, add = copybook.PluginsNoFiles, copybook.PluginsAddFile
	}
	setText(b.empty, copybook.Text(none))
	b.empty.SetVisible(len(v.lines)+len(v.gone) == 0)
	if text := copybook.Text(add); b.add.Label() != text {
		b.add.SetLabel(text)
	}
	b.add.SetVisible(v.adds && !b.manual.Visible())
	setOptional(b.failure, v.failure)

	b.lines.show(v.lines)
	if v.total > 0 {
		text := copybook.PluginsShowAll(v.total)
		if v.all {
			text = copybook.Text(copybook.PluginsShowFewer)
		}
		if b.all.Label() != text {
			b.all.SetLabel(text)
		}
	}
	b.shows(b.all, v.total > 0)
	if len(v.gone) > 0 {
		text := copybook.PluginsMissing(len(v.gone), len(v.lines) > 0)
		if b.missingText.Text() != text || b.open.Visible() != v.opened {
			b.missingText.SetText(text)
			accessibleLabel(b.missing, copybook.PluginsA11yMissing(text, v.opened))
		}
	}
	b.open.SetVisible(v.opened)
	b.closed.SetVisible(!v.opened)
	b.shows(b.missing, len(v.gone) > 0)
	if v.opened {
		b.gone.show(v.gone)
	} else {
		b.gone.show(nil)
	}
}

// shows shows or hides a fold's button, which takes no focus with it.
func (b *pathBox) shows(fold *gtk.Button, on bool) {
	if !on && holdsFocus(fold) {
		b.focusAdd()
	}
	fold.SetVisible(on)
}

// focusAdd takes the focus of something that is about to go away.
func (b *pathBox) focusAdd() {
	if b.add.Visible() {
		b.add.GrabFocus()
	} else {
		b.path.GrabFocus()
	}
}

// holdsFocus reports whether the window's focus is on w or in it.
func holdsFocus(w gtk.Widgetter) bool {
	base := gtk.BaseWidget(w)
	root := base.Root()
	if root == nil {
		return false
	}
	f := root.Focus()
	return f != nil && (gtk.BaseWidget(f).Eq(base) || gtk.BaseWidget(f).IsAncestor(w))
}

func (b *pathLines) show(lines []pathLine) {
	live := make(map[string]bool, len(lines))
	for _, l := range lines {
		live[l.id] = true
	}
	for id, r := range b.byID {
		if live[id] {
			continue
		}
		if holdsFocus(r.root) {
			b.of.focusAdd()
		}
		b.box.Remove(r.root)
		delete(b.byID, id)
	}
	var before gtk.Widgetter
	order := make([]string, len(lines))
	for i, l := range lines {
		order[i] = l.id
		r := b.byID[l.id]
		if r == nil {
			r = b.of.newRow(l)
			b.byID[l.id] = r
			b.box.InsertChildAfter(r.root, before)
		} else if i >= len(b.order) || b.order[i] != l.id {
			b.box.ReorderChildAfter(r.root, before)
		}
		r.show(l)
		before = r.root
	}
	b.order = order
	b.box.SetVisible(len(lines) > 0)
}

func (b *pathBox) newRow(l pathLine) *pathRow {
	r := &pathRow{}
	id := l.id
	r.path = label(l.path, style.ClassRowTitle)
	r.path.SetEllipsize(pango.EllipsizeStart) // the end tells paths apart
	r.path.SetHExpand(true)
	r.path.SetTooltipText(l.path)
	line := gtk.NewBox(gtk.OrientationHorizontal, style.Space12)
	line.Append(r.path)
	if l.asked {
		r.use = newToggle(func(on any) { b.do.flip(id, on.(bool)) })
		accessibleLabel(r.use.sw, copybook.PluginsA11yFolder(l.path))
		line.Append(r.use.sw)
	} else {
		r.remove = gtk.NewButtonWithLabel(copybook.Text(copybook.PluginsRemove))
		r.remove.AddCSSClass(style.ClassQuiet)
		accessibleLabel(r.remove, copybook.PluginsA11yRemove(l.path))
		r.remove.ConnectClicked(func() { b.do.remove(id) })
		line.Append(r.remove)
	}
	r.note = wrapped("", style.ClassDescription)
	r.note.AddCSSClass(style.ClassWarn)
	r.failure = failureLabel()
	r.root = gtk.NewBox(gtk.OrientationVertical, 0)
	r.root.Append(line)
	r.root.Append(r.note)
	r.root.Append(r.failure)
	r.shown.id = "\x00" // so that the first show paints
	return r
}

func (r *pathRow) show(l pathLine) {
	if r.use != nil {
		r.use.set(l.on)
	}
	if l == r.shown {
		return
	}
	r.shown = l
	setOptional(r.note, l.note)
	setOptional(r.failure, l.failure)
}

func failureLabel() *gtk.Label {
	l := wrapped("", style.ClassRowTitle)
	l.AddCSSClass(style.ClassBad)
	l.SetVisible(false)
	return l
}

func setClass(w interface {
	AddCSSClass(string)
	RemoveCSSClass(string)
	HasCSSClass(string) bool
}, class string, on bool) {
	if w.HasCSSClass(class) == on {
		return
	}
	if on {
		w.AddCSSClass(class)
	} else {
		w.RemoveCSSClass(class)
	}
}
