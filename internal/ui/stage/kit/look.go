package kit

import (
	"errors"
	"math"
	"path/filepath"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	PanelW = 360
	// HUDRoom is what the HUD capsule needs in the middle of its edge: the widest it opens to
	// and some air. The bar and the foot of a full screen keep it free of words.
	HUDRoom = style.PanelMaxW + 2*style.Space16

	// The size a view's window opens at, less on a small screen.
	WindowW = 1100
	WindowH = 760

	ColumnMax  = 760 // the widest a column of text and images gets
	ColumnTall = 3   // an image in a column is at most this many times as tall as wide

	// PanelPageH is a page's height in a corner panel; its content can't say.
	PanelPageH = 270

	// SlowMS is how long the image before stays while the next one is read. A decode that takes
	// longer gives way to a word about it, so an old image never passes for the new one.
	SlowMS = 150

	// MaxEnlarge is how far a small bitmap grows to fill its box. Past it there is only blur.
	MaxEnlarge = 4
	// The board under see-through images is mid gray, so black and white drawings both show.
	CheckSize  = 16
	CheckDark  = 0x767676
	CheckLight = 0x828282
)

// Metrics are one place's measures in logical px.
type Metrics struct {
	Pad     int // free at the sides
	Bar     int
	Foot    int // with words in it
	FootLow int // with only the hint
	FootOff int // with nothing
	CardMin int
}

// Places are the measures of each mode.
var Places = map[core.ViewMode]Metrics{
	core.ViewFullscreen: {Pad: 32, Bar: 72, Foot: 96, FootLow: 64, FootOff: 32, CardMin: CardMin},
	core.ViewWindow:     {Pad: 24, Bar: 56, Foot: 76, FootLow: 48, FootOff: 24, CardMin: 220},
	core.ViewPanel:      {Pad: 16, Bar: 52, Foot: 72, FootLow: 40, FootOff: 16, CardMin: 140},
}

// FootHeight is the room under the content. It depends on the whole view, not on the item, so
// nothing moves from one slide to the next.
func (m Metrics) FootHeight(v core.View) int {
	if v.HTML == "" && v.Layout == core.LayoutSlides {
		for _, o := range v.Items {
			if o.Kind == core.ItemImage && (o.Title != "" || o.Caption != "") {
				return m.Foot
			}
		}
	}
	switch {
	case v.Hint != "":
		return m.FootLow
	case v.HTML != "":
		return 0 // the page goes down to the edge
	}
	return m.FootOff
}

// Words is the item whose title and caption the foot says: the image shown as a slide. Any other
// slide says its own.
func Words(v core.View) core.ViewItem {
	if v.HTML == "" && v.Layout == core.LayoutSlides && len(v.Items) > 0 {
		if it := v.Items[Current(v)]; it.Kind == core.ItemImage {
			return it
		}
	}
	return core.ViewItem{}
}

// FitImage is the largest size with w:h's proportions inside the box, at most MaxEnlarge times
// the image.
func FitImage(w, h, boxW, boxH int) (int, int) {
	s := min(float64(boxW)/float64(w), float64(boxH)/float64(h), MaxEnlarge)
	return max(1, int(math.Round(float64(w)*s))), max(1, int(math.Round(float64(h)*s)))
}

// Prose is the text of an item that isn't an image. A heading or a button may come as its title.
func Prose(it core.ViewItem) string {
	if (it.Kind == core.ItemHeading || it.Kind == core.ItemButton) && it.Text == "" {
		return it.Title
	}
	return it.Text
}

// ImageName is what an image is called when it can't be seen.
func ImageName(it core.ViewItem) string {
	if it.Title != "" {
		return it.Title
	}
	return filepath.Base(it.Path)
}

// Excuse is the sentence shown in place of an image.
func Excuse(err error) copybook.Key {
	var no NoLoaderError
	switch {
	case errors.As(err, &no) && no.Format == FormatWebP:
		return copybook.StageImageWebP
	case errors.As(err, &no) && no.Format == FormatSVG:
		return copybook.StageImageSVG
	case errors.As(err, &no):
		return copybook.StageImageFormat
	case errors.Is(err, ErrMissing):
		return copybook.StageImageMissing
	case errors.Is(err, ErrUnreadable):
		return copybook.StageImageUnreadable
	case errors.Is(err, ErrTooLarge):
		return copybook.StageImageTooLarge
	case errors.Is(err, ErrUnsupported):
		return copybook.StageImageUnsupported
	}
	return copybook.StageImageBroken
}
