//go:build linux

package stage

import (
	"errors"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// slowMS is how long the image before stays while the next one is read. A decode that takes
// longer gives way to a word about it, so an old image never passes for the new one.
const slowMS = 150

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
	key     imageKey // what is shown or awaited; the zero key is nothing
	shown   *picture // nil while awaited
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
func (v *imageView) expect(k imageKey) {
	if v.key == k {
		return
	}
	v.key, v.shown = k, nil
	if !v.loading {
		v.clear()
		return
	}
	if v.slow == 0 {
		v.slow = coreglib.TimeoutAdd(slowMS, func() bool {
			v.slow = 0
			v.clear()
			v.say(copybook.StageLoading)
			return false
		})
	}
}

// show draws p, the image for k.
func (v *imageView) show(k imageKey, p *picture) {
	if v.key == k && v.shown == p {
		return
	}
	v.stopWaiting()
	v.key, v.shown = k, p
	if p.err != nil || p.tex == nil {
		v.clear()
		v.say(excuse(p.err))
		return
	}
	v.message.SetVisible(false)
	fit := gtk.ContentFitContain
	if p.small {
		fit = gtk.ContentFitScaleDown
	}
	v.pic.SetContentFit(fit)
	v.pic.SetPaintable(p.tex)
}

// blank forgets the image, and with it the view's hold on its pixels.
func (v *imageView) blank() {
	if v.key == (imageKey{}) {
		return
	}
	v.stopWaiting()
	v.key, v.shown = imageKey{}, nil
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

// excuse is the sentence shown in place of an image.
func excuse(err error) copybook.Key {
	var no noLoaderError
	switch {
	case errors.As(err, &no) && no.format == formatWebP:
		return copybook.StageImageWebP
	case errors.As(err, &no) && no.format == formatSVG:
		return copybook.StageImageSVG
	case errors.As(err, &no):
		return copybook.StageImageFormat
	case errors.Is(err, errMissing):
		return copybook.StageImageMissing
	case errors.Is(err, errUnreadable):
		return copybook.StageImageUnreadable
	case errors.Is(err, errTooLarge):
		return copybook.StageImageTooLarge
	case errors.Is(err, errUnsupported):
		return copybook.StageImageUnsupported
	}
	return copybook.StageImageBroken
}
