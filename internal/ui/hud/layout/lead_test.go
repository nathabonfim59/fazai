package layout_test

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

func TestMovingStatesShowTheFieldAndStillOnesAnIcon(t *testing.T) {
	entry := visible(core.StateIdle)
	entry.EntryOpen = true
	notice := visible(core.StateIdle)
	notice.Notice = "Nothing was heard"
	for _, c := range []struct {
		name string
		view hudmodel.View
		want layout.Lead
	}{
		{"hidden", hudmodel.View{}, layout.Lead{}},
		{"listening", visible(core.StateListening), layout.Lead{}},
		{"transcribing", visible(core.StateTranscribing), layout.Lead{}},
		{"thinking", visible(core.StateThinking), layout.Lead{}},
		{"acting", visible(core.StateActing), layout.Lead{}},
		{"waiting", waiting(false, false), layout.Lead{Icon: icon.Hand}},
		{"paused", visible(core.StatePaused), layout.Lead{Icon: icon.Pause}},
		{"done", visible(core.StateDone), layout.Lead{Icon: icon.Done}},
		{"error", visible(core.StateError), layout.Lead{Icon: icon.Failed}},
		{"entry", entry, layout.Lead{Icon: icon.Pencil}},
		{"notice", notice, layout.Lead{Icon: icon.Info}},
		{"idle yolo", hudmodel.View{State: core.StateIdle, Yolo: true}, layout.Lead{None: true}},
	} {
		if got := layout.LeadFor(layout.Present(c.view)); got != c.want {
			t.Errorf("%s: lead = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestHeaderTitle(t *testing.T) {
	entry := visible(core.StateIdle)
	entry.EntryOpen = true
	notice := visible(core.StateIdle)
	notice.Notice = "Nothing was heard"
	for _, c := range []struct {
		name string
		view hudmodel.View
		want string
	}{
		{"thinking", visible(core.StateThinking), copybook.Text(copybook.HUDThinking)},
		{"waiting", waiting(false, false), copybook.Text(copybook.HUDWaiting)},
		{"entry", entry, copybook.Text(copybook.HUDEntryTitle)},
		{"notice", notice, copybook.Text(copybook.WindowTitle)},
		{"idle yolo", hudmodel.View{State: core.StateIdle, Yolo: true}, ""},
	} {
		if got := layout.Title(layout.Present(c.view)); got != c.want {
			t.Errorf("%s: title = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestIslandHugsItsHeaderWithinBounds(t *testing.T) {
	if got := layout.FitWidth(layout.Island, 170, 1920); got != 170+2*layout.Border {
		t.Errorf("island = %d, want its header and hairline", got)
	}
	if got := layout.FitWidth(layout.Island, 171, 1920); got != 172+2*layout.Border {
		t.Errorf("island with an odd header = %d, want the next even width", got)
	}
	if got := layout.FitWidth(layout.Island, 5000, 1920); got != layout.BannerW {
		t.Errorf("a long island is %d wide, want at most a banner", got)
	}
	if got := layout.FitWidth(layout.Island, 5000, 300); got > 300-2*layout.OutputInset {
		t.Errorf("island is %d wide on a 300 output", got)
	}
	if got := layout.FitWidth(layout.Island, 0, 0); got < style.IslandH {
		t.Errorf("an empty island is %d wide, narrower than it is high", got)
	}
	for _, s := range []layout.Shape{layout.Hidden, layout.Banner, layout.Panel} {
		if got, want := layout.FitWidth(s, 40, 1920), layout.Width(s, 1920); got != want {
			t.Errorf("shape %d = %d wide, want the fixed %d", s, got, want)
		}
	}
}
