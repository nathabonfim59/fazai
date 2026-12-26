package hyprland

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"time"

	"github.com/nathabonfim59/fazai/internal/desktop"
)

var (
	// ErrCaptureRefused means Hyprland gave a black picture instead of the screen.
	ErrCaptureRefused = errors.New("Hyprland doesn't let fazai see the screen. In Hyprland's configuration, allow screencopy for fazai or turn off ecosystem.enforce_permissions, then start Hyprland again")
	// ErrCaptureAsked means Hyprland asked the user, and nobody answered before the capture ended.
	ErrCaptureAsked = errors.New("Hyprland asked whether fazai may see the screen and got no answer in time. Choose Allow and remember when it asks again, or allow screencopy for fazai in Hyprland's configuration")
)

// PermissionsEnforced reports whether Hyprland asks before a program sees the screen
// (ecosystem.enforce_permissions, off by default).
func (c *Client) PermissionsEnforced(ctx context.Context) (bool, error) {
	var o struct {
		Int  int  `json:"int"` // before 0.55
		Bool bool `json:"bool"`
	}
	if err := c.get(ctx, "getoption ecosystem:enforce_permissions", &o); err != nil {
		return false, err
	}
	return o.Bool || o.Int != 0, nil
}

// CheckCapture turns the two ways in which Hyprland withholds the screen into errors that say so:
// a program that was refused gets a black picture with one line of text, and one that is being
// asked about gets nothing until its time is over.
func (c *Client) CheckCapture(ctx context.Context, got desktop.Capture, err error) error {
	switch {
	case err != nil && !errors.Is(err, os.ErrDeadlineExceeded):
		return err
	case err == nil && !looksRefused(got.Image):
		return nil
	}
	// The capture may have used up the caller's time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	enforced, askErr := c.PermissionsEnforced(ctx)
	switch {
	case askErr == nil && !enforced:
		return err // a slow capture, or a screen that happens to look like that
	case err != nil:
		return fmt.Errorf("%w (%w)", ErrCaptureAsked, err)
	}
	return ErrCaptureRefused
}

// looksRefused recognizes the picture of a refused capture: black but for one line of small white
// text in the middle. On a rotated monitor the line may stand upright, and where the font is smoothed
// for the screen's subpixels its edges have colors.
func looksRefused(img *image.RGBA) bool {
	if img == nil || img.Bounds().Empty() {
		return false
	}
	b := img.Bounds()
	var text image.Rectangle
	white := false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[img.PixOffset(b.Min.X, y):]
		for x := range b.Dx() {
			r, g, bl := row[4*x], row[4*x+1], row[4*x+2]
			if r|g|bl == 0 {
				continue
			}
			white = white || min(r, g, bl) > 250
			text = text.Union(image.Rect(b.Min.X+x, y, b.Min.X+x+1, y+1))
			if text.Dx() > maxLine || text.Dy() > maxLine || min(text.Dx(), text.Dy()) > maxLineHeight {
				return false
			}
		}
	}
	if !white {
		return false // a screen that is simply black, or something else on it
	}
	off := text.Min.Add(text.Max).Sub(b.Min.Add(b.Max)).Div(2)
	return max(off.X, -off.X) <= maxLineHeight && max(off.Y, -off.Y) <= maxLineHeight
}

// Hyprland writes its line at 20 pixels, whatever the scale.
const (
	maxLine       = 900
	maxLineHeight = 60
)
