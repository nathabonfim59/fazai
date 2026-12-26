//go:build darwin

package cocoa

import (
	"image/color"
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

func TestInksCanBeRead(t *testing.T) {
	rgb := func(c uint32) color.NRGBA {
		return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
	}
	for name, ink := range map[string]Ink{"muted": inkMuted, "warn": inkWarn, "bad": inkBad, "link": inkLink} {
		if got := uitest.ContrastRatio(rgb(ink.Light), rgb(windowBehind.Light)); got < 4.5 {
			t.Errorf("%s on a light window is %.2f:1", name, got)
		}
		if got := uitest.ContrastRatio(rgb(ink.Dark), rgb(windowBehind.Dark)); got < 4.5 {
			t.Errorf("%s on a dark window is %.2f:1", name, got)
		}
	}
}

func TestInkOfAControl(t *testing.T) {
	for _, c := range []struct {
		ctl  Control
		want Ink
		own  bool
	}{
		{Control{Kind: ControlText}, Ink{}, false},
		{Control{Kind: ControlText, Muted: true}, inkMuted, true},
		{Control{Kind: ControlText, Muted: true, Tone: ToneBad}, inkBad, true},
		{Control{Kind: ControlText, Tone: ToneWarn}, inkWarn, true},
		{Control{Kind: ControlFlat}, inkLink, true},
		{Control{Kind: ControlItems}, inkMuted, true},
	} {
		if ink, own := inkOf(c.ctl); ink != c.want || own != c.own {
			t.Errorf("%+v has %+v, %t", c.ctl, ink, own)
		}
	}
}
