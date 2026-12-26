//go:build linux

package setup

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// groupSection offers the input group under the checks. It is hidden unless it helps.
type groupSection struct {
	box     *gtk.Box
	before  *gtk.Box // everything but the note: gone once only a new login is missing
	command *gtk.Label
	add     *gtk.Button
	note    *gtk.Label
}

// OfferGroup has the page offer to add the user to the input group. Call it before the first
// Open; without it nothing is offered.
func (p *Page) OfferGroup(a GroupAdder) { p.adder = a }

func (p *Page) buildGroup() *gtk.Box {
	g := &p.group
	g.command = mono("")
	g.add = gtk.NewButtonWithLabel(copybook.Text(copybook.SetupGroupAdd))
	g.add.SetHAlign(gtk.AlignStart)
	g.add.SetMarginStart(style.RowInset)
	p.connect(g.add, p.onAddToGroup)
	g.note = note("")
	g.note.SetVisible(false)
	g.before = section(
		note(copybook.Text(copybook.SetupGroupWhat)),
		note(copybook.Text(copybook.SetupGroupMeans)),
		note(copybook.Text(copybook.SetupGroupRuns)),
		codeCard(g.command),
		note(copybook.Text(copybook.SetupGroupAfter)),
		g.add,
	)
	g.box = section(heading(copybook.SetupGroupTitle), g.before, g.note)
	g.box.SetVisible(false)
	return g.box
}

// refreshGroup reads the system again and shows the outcome.
func (p *Page) refreshGroup() {
	if p.offer == nil {
		return
	}
	p.offer.read(p.model.TakeoverBroken())
	p.paintGroup()
}

func (p *Page) paintGroup() {
	v, old := p.offer.view(), p.groupShown
	if v == old {
		return
	}
	p.groupShown = v
	g := &p.group
	g.before.SetVisible(v.shown && !v.login)
	g.command.SetText(v.command)
	if v.button != "" {
		g.add.SetLabel(v.button)
	}
	g.add.SetSensitive(v.can)
	setNote(g.note, old.note, v.note)
	g.box.SetVisible(v.shown)
	if v.note != "" && v.note != old.note && g.box.Mapped() {
		g.note.Announce(v.note, gtk.AccessibleAnnouncementPriorityMedium)
	}
}

// onAddToGroup starts the one command. The offer refuses a press that may be the agent's.
func (p *Page) onAddToGroup() {
	if p.closed || p.offer == nil {
		return
	}
	ok := p.offer.begin(p.ctl.Status().State)
	p.paintGroup()
	if !ok {
		return
	}
	go func() {
		failure := p.adder.Add(context.Background())
		p.post(func() {
			if p.closed {
				return
			}
			p.offer.ended(failure)
			p.refreshGroup()
		})
	}()
}
