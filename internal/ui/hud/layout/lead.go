package layout

import (
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Lead is what the header starts with. While fazai listens or works, that is the moving dot
// field. Every state that holds still shows an icon saying what it is, so the state never
// rests on color alone. Icon is "" for the field.
type Lead struct {
	Icon icon.Icon
	// None shows neither, for the idle Yolo marker, which has its own icon.
	None bool
}

// LeadFor picks the mark for s.
func LeadFor(s Scene) Lead {
	switch {
	case s.Shape == Hidden || s.Field == dots.Voice || s.Field == dots.Work:
		return Lead{}
	case s.Entry:
		return Lead{Icon: icon.Pencil}
	case s.StateClass == classWaiting:
		return Lead{Icon: icon.Hand}
	case s.StateClass == classPaused:
		return Lead{Icon: icon.Pause}
	case s.StateClass == classDone:
		return Lead{Icon: icon.Done}
	case s.StateClass == classError:
		return Lead{Icon: icon.Failed}
	case s.Shape == Panel:
		return Lead{Icon: icon.Info} // a notice with no turn behind it
	case s.Yolo:
		return Lead{None: true}
	}
	return Lead{}
}

// Title is the header's text when it carries no live words: the state's label or the step. The
// entry and a lone notice have no state to name, so they say what they are.
func Title(s Scene) string {
	switch {
	case s.Label != "":
		return s.Label
	case s.Entry:
		return copybook.Text(copybook.HUDEntryTitle)
	case s.Shape == Panel && s.StateClass == "":
		return copybook.Text(copybook.WindowTitle)
	}
	return ""
}

// FitWidth is the outer width for shape with a header that asks for natural px inside the
// border. An island hugs its header, up to a banner; the others keep their fixed width, so
// they don't change size with every word or step.
func FitWidth(shape Shape, natural, outputW int) int {
	if shape != Island {
		return Width(shape, outputW)
	}
	w := min(natural+2*Border+1, BannerW)
	if outputW > 0 {
		w = min(w, outputW-2*OutputInset)
	}
	w = max(w, style.IslandH*2)
	// Even, so the capsule can sit exactly in the middle of an even output.
	return w - w%2
}
