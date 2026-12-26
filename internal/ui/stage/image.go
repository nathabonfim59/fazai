//go:build linux

package stage

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// imageView is the place one image is shown in. It never asks for the image's own size: its
// owner decides how much room there is.
type imageView struct {
	root    *gtk.Overlay
	pic     *gtk.Picture
	message *gtk.Box
	mark    *icon.Widget
	label   *gtk.Label

	loading bool // says so when an image takes a while
	slow    coreglib.SourceHandle
	key     kit.ImageKey // what is shown or awaited; the zero key is nothing
	shown   *picture     // nil while awaited
}

func newImageView(loading bool) *imageView {
	v := &imageView{loading: loading}
	v.pic = gtk.NewPicture()
	v.pic.SetCanShrink(true)
	v.pic.SetCanTarget(false)

	v.mark = icon.New(icon.Picture, style.Space24)
	v.label = plain("", style.StageMessage)
	v.label.SetJustify(gtk.JustifyCenter)
	wrap(v.label)
	v.message = gtk.NewBox(gtk.OrientationVertical, style.Space8)
	v.message.AddCSSClass(style.StageMessage)
	v.message.SetHAlign(gtk.AlignCenter)
	v.message.SetVAlign(gtk.AlignCenter)
	v.message.SetMarginStart(style.Space16)
	v.message.SetMarginEnd(style.Space16)
	v.message.Append(v.mark)
	v.message.Append(v.label)
	v.message.SetVisible(false)
	v.message.SetCanTarget(false)

	v.root = gtk.NewOverlay()
	v.root.SetChild(gtk.NewBox(gtk.OrientationVertical, 0))
	v.root.AddOverlay(v.pic)
	v.root.AddOverlay(v.message)
	return v
}

// describe names the image for assistive technology.
func (v *imageView) describe(name string) { v.pic.SetAlternativeText(name) }

// expect starts waiting for k's image; one already shown for k stays.
func (v *imageView) expect(k kit.ImageKey) {
	if v.key == k {
		return
	}
	v.key, v.shown = k, nil
	if !v.loading {
		v.clear()
		return
	}
	if v.slow == 0 {
		v.slow = coreglib.TimeoutAdd(kit.SlowMS, func() bool {
			v.slow = 0
			v.clear()
			v.say(copybook.StageLoading)
			return false
		})
	}
}

// show draws p, the image for k.
func (v *imageView) show(k kit.ImageKey, p *picture) {
	if v.key == k && v.shown == p {
		return
	}
	v.stopWaiting()
	v.key, v.shown = k, p
	if p.Err != nil || p.Tex == nil {
		v.clear()
		v.say(kit.Excuse(p.Err))
		return
	}
	v.message.SetVisible(false)
	fit := gtk.ContentFitContain
	if p.Small {
		fit = gtk.ContentFitScaleDown
	}
	v.pic.SetContentFit(fit)
	v.pic.SetPaintable(p.Tex)
}

// blank forgets the image, and with it the view's hold on its pixels.
func (v *imageView) blank() {
	if v.key == (kit.ImageKey{}) {
		return
	}
	v.stopWaiting()
	v.key, v.shown = kit.ImageKey{}, nil
	v.clear()
	v.message.SetVisible(false)
}

func (v *imageView) clear() { v.pic.SetPaintable(nil) }

func (v *imageView) say(k copybook.Key) {
	setText(v.label, copybook.Text(k))
	v.message.SetVisible(true)
}

func (v *imageView) stopWaiting() {
	if v.slow != 0 {
		coreglib.SourceRemove(v.slow)
		v.slow = 0
	}
}
