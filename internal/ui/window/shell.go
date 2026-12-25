//go:build linux

package window

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// navItem is one sidebar entry: its copy and its line icon.
type navItem struct {
	label copybook.Key
	icon  icon.Icon
}

var navItems = [pageCount]navItem{
	PageConversations: {copybook.WindowNavConversations, icon.Chat},
	PageSettings:      {copybook.WindowNavSettings, icon.Sliders},
	PagePlugins:       {copybook.WindowNavPlugins, icon.Plug},
	PageSetup:         {copybook.WindowNavSetup, icon.Checklist},
}

// navPressName names the page buttons' press gesture, apart from GtkButton's own.
const navPressName = "fazai-nav-press"

// shell is the window's widget tree: a SidebarW sidebar with the brand row (which is also
// the window's drag handle and carries the window controls), the page buttons and a foot
// with the version and the agent, then the raised panel holding the pages. Pages own their header and scrolling; the shell never
// scrolls, so each page scrolls on its own.
type shell struct {
	root   *gtk.Box
	nav    [pageCount]*gtk.ToggleButton // nil for a page the window doesn't have
	stack  *gtk.Stack
	about  *gtk.Label // the version, hidden when it isn't known
	agent  *gtk.Label // the saved agent, hidden when it isn't known
	foot   *gtk.Box
	cur    PageID // -1 before the first page is shown
	closed bool   // set by close: deferred work finds the widgets gone
}

// newShell builds the tree. pressed runs when a page button is pressed or activated from
// the keyboard; it must make that page current (see selectPage). has reports the pages there are.
func newShell(pressed func(PageID), has func(PageID) bool) *shell {
	s := &shell{cur: -1}

	content := gtk.NewBox(gtk.OrientationVertical, 0)
	content.AddCSSClass(style.ClassSidebar)
	content.SetSizeRequest(style.SidebarW, -1)
	content.Append(brandRow())
	content.Append(s.navList(pressed, has))
	content.Append(s.footer())
	// A scrolled window that never scrolls and does not propagate its child's natural size
	// asks for the child's minimum as its natural size too: the column is SidebarW wide
	// whatever the labels or the window controls would like, as long as they can shrink to
	// it (the name ellipsizes, the controls are compact).
	sidebar := gtk.NewScrolledWindow()
	sidebar.SetPolicy(gtk.PolicyNever, gtk.PolicyNever)
	sidebar.SetPropagateNaturalWidth(false)
	sidebar.SetPropagateNaturalHeight(false)
	sidebar.SetHExpand(false)
	sidebar.SetChild(content)

	// The panel stays clear of the window edge by the same step on every free side, and
	// clips its pages to its rounded corners.
	panel := gtk.NewBox(gtk.OrientationVertical, 0)
	panel.AddCSSClass(style.ClassPanel)
	panel.SetHExpand(true)
	panel.SetVExpand(true)
	panel.SetMarginTop(style.Space8)
	panel.SetMarginEnd(style.Space8)
	panel.SetMarginBottom(style.Space8)
	panel.SetOverflow(gtk.OverflowHidden)

	// Not homogeneous: only the visible page is measured, so a page shown once never
	// inflates the window's size. No transition: navigation is instant.
	s.stack = gtk.NewStack()
	s.stack.SetHhomogeneous(false)
	s.stack.SetVhomogeneous(false)
	s.stack.SetInterpolateSize(false)
	s.stack.SetTransitionType(gtk.StackTransitionTypeNone)
	s.stack.SetHExpand(true)
	s.stack.SetVExpand(true)
	panel.Append(s.stack)

	s.root = gtk.NewBox(gtk.OrientationHorizontal, 0)
	s.root.Append(sidebar)
	s.root.Append(panel)
	return s
}

// brandRow is the sidebar's top row: the product name between the window controls GTK
// places by the desktop's decoration layout. It is the window's drag handle, so the window
// needs no titlebar. The name ellipsizes before it can widen the sidebar.
func brandRow() gtk.Widgetter {
	row := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	row.SetSizeRequest(-1, style.HeaderH)
	// Level with the page header, which starts at the panel's top margin.
	row.SetMarginTop(style.Space8)
	row.SetMarginStart(style.Space8 + style.Space12) // the nav icons' column
	row.SetMarginEnd(style.Space8)

	start := gtk.NewWindowControls(gtk.PackStart)
	start.SetVAlign(gtk.AlignCenter)
	name := gtk.NewLabel(copybook.Text(copybook.WindowTitle))
	name.AddCSSClass(style.ClassTitle)
	name.SetXAlign(0)
	name.SetEllipsize(pango.EllipsizeEnd)
	name.SetHExpand(true)
	name.SetVAlign(gtk.AlignCenter)
	end := gtk.NewWindowControls(gtk.PackEnd)
	end.SetVAlign(gtk.AlignCenter)
	row.Append(start)
	row.Append(brandMark())
	row.Append(name)
	row.Append(end)

	handle := gtk.NewWindowHandle()
	handle.SetChild(row)
	return handle
}

// footer says which fazai this is and what it runs on. It keeps to the panel's bottom edge.
func (s *shell) footer() gtk.Widgetter {
	line := func(class ...string) *gtk.Label {
		l := gtk.NewLabel("")
		l.SetXAlign(0)
		l.SetEllipsize(pango.EllipsizeEnd)
		l.SetVisible(false)
		for _, c := range class {
			l.AddCSSClass(c)
		}
		return l
	}
	s.about = line(style.ClassMeta, style.ClassTabular)
	s.agent = line(style.ClassMeta)
	s.foot = gtk.NewBox(gtk.OrientationVertical, style.Space4)
	s.foot.AddCSSClass(style.ClassFooter)
	s.foot.Append(s.about)
	s.foot.Append(s.agent)
	s.foot.SetVisible(false)

	push := gtk.NewBox(gtk.OrientationVertical, 0)
	push.SetVExpand(true)
	push.SetVAlign(gtk.AlignFill)
	s.foot.SetVAlign(gtk.AlignEnd)
	s.foot.SetVExpand(true)
	push.Append(s.foot)
	return push
}

// setAbout fills the foot; an empty part takes no room.
func (s *shell) setAbout(version, agent string) {
	if agent != "" {
		agent = copybook.WindowRunsOn(agent)
	}
	for _, l := range []struct {
		label *gtk.Label
		text  string
	}{{s.about, version}, {s.agent, agent}} {
		if l.label.Text() != l.text {
			l.label.SetText(l.text)
		}
		l.label.SetVisible(l.text != "")
	}
	s.foot.SetVisible(version != "" || agent != "")
}

// brandMark is fazai's own mark, the capsule with its status dot, as in docs/public/mark.svg.
func brandMark() gtk.Widgetter {
	const w, h = 20, 12
	a := gtk.NewDrawingArea()
	a.SetContentWidth(w)
	a.SetContentHeight(h)
	a.SetVAlign(gtk.AlignCenter)
	a.SetCanTarget(false)
	fill := func(cr *cairo.Context, c style.RGB) {
		cr.SetSourceRGB(float64(c.R)/255, float64(c.G)/255, float64(c.B)/255)
		cr.Fill()
	}
	pill := func(cr *cairo.Context, x, y, w, h float64) {
		cr.NewPath()
		cr.Arc(x+w-h/2, y+h/2, h/2, -math.Pi/2, math.Pi/2)
		cr.Arc(x+h/2, y+h/2, h/2, math.Pi/2, 3*math.Pi/2)
		cr.ClosePath()
	}
	a.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		y := float64(height-h) / 2
		pill(cr, 0, y, w, h)
		fill(cr, style.Dark.ButtonEdge)
		pill(cr, 1, y+1, w-2, h-2)
		fill(cr, style.HUDPlate)
		cr.NewPath()
		cr.Arc(6, y+h/2, 2.25, 0, 2*math.Pi)
		fill(cr, style.HUDFocus)
		pill(cr, 10, y+h/2-1, 6, 2)
		fill(cr, style.HUDLabel)
	})
	return a
}

// navList builds the grouped page buttons. Grouped toggle buttons give assistive
// technology a pressed state on the current page; selection lands on press.
func (s *shell) navList(pressed func(PageID), has func(PageID) bool) gtk.Widgetter {
	list := gtk.NewBox(gtk.OrientationVertical, style.Space2)
	list.SetMarginStart(style.Space8)
	list.SetMarginEnd(style.Space8)
	accessibleLabel(list, copybook.Text(copybook.WindowNav))

	for i, item := range navItems {
		id := PageID(i)
		if !has(id) {
			continue
		}
		b := gtk.NewToggleButton()
		b.AddCSSClass(style.ClassNav)
		b.SetChild(navContent(item))
		accessibleLabel(b, copybook.Text(item.label))
		if id > 0 {
			b.SetGroup(s.nav[0])
		}

		// Capture phase, so the page changes on press, before the button sees the release.
		click := gtk.NewGestureClick()
		click.SetName(navPressName)
		click.SetButton(1)
		click.SetPropagationPhase(gtk.PhaseCapture)
		click.ConnectPressed(func(int, float64, float64) { pressed(id) })
		b.AddController(click)

		// Keyboard activation turns a button on. A button turning off is the group handing
		// the selection to another one, which happens before the new one is on, so it is
		// checked once that is settled (see reassert), never from inside the toggle.
		b.ConnectToggled(func() {
			if b.Active() {
				pressed(id)
				return
			}
			coreglib.IdleAdd(func() { s.reassert(id) })
		})
		s.nav[id] = b
		list.Append(b)
	}
	return list
}

func navContent(item navItem) gtk.Widgetter {
	row := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	label := gtk.NewLabel(copybook.Text(item.label))
	label.SetXAlign(0)
	label.SetEllipsize(pango.EllipsizeEnd)
	label.SetHExpand(true)
	row.Append(icon.New(item.icon, style.IconSize, style.ClassIcon))
	row.Append(label)
	return row
}

// reassert turns a page button back on if it is still the current page's: grouped toggle
// buttons never untoggle the active one on click, and this keeps that true whatever GTK
// does. A button that went off because another page became current stays off.
func (s *shell) reassert(id PageID) {
	if !s.closed && s.cur == id && !s.nav[id].Active() {
		s.nav[id].SetActive(true)
	}
}

// selectPage marks id as current in the sidebar and shows its root in the panel. The
// router calls it after the current page changed, so the toggle this causes finds id
// already current and does nothing.
func (s *shell) selectPage(id PageID, root gtk.Widgetter) {
	s.cur = id
	for i, b := range s.nav {
		if b == nil {
			continue
		}
		if PageID(i) == id {
			b.AddCSSClass(style.ClassSelected)
		} else {
			b.RemoveCSSClass(style.ClassSelected)
		}
	}
	if !s.nav[id].Active() {
		s.nav[id].SetActive(true)
	}
	s.stack.SetVisibleChild(root)
}

// attach adds a freshly built page's root to the panel.
func (s *shell) attach(root gtk.Widgetter) {
	s.stack.AddChild(root)
}

func accessibleLabel(a interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, text string) {
	a.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
}
