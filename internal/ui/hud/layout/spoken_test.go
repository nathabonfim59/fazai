package layout_test

import (
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
)

func TestSpoken(t *testing.T) {
	ask := hudmodel.View{Visible: true, State: core.StateWaiting, HasApproval: true, AssistantMessage: "Three quotes.", AssistantComplete: true,
		Approval: hudmodel.Approval{ID: "a", Title: "Run a command?", Risk: "Runs on your computer", Detail: "rm \u202egpj.exe"}}
	for name, c := range map[string]struct {
		v    hudmodel.View
		want string
	}{
		"hidden":    {hudmodel.View{}, ""},
		"marker":    {hudmodel.View{Yolo: true}, "fazai status\nYolo mode"},
		"question":  {ask, "fazai status\nApproval needed\nRun a command?\nRuns on your computer\nrm \ufffdgpj.exe"},
		"streaming": {hudmodel.View{Visible: true, State: core.StateThinking, AssistantMessage: "Three"}, "fazai status\nThinking…"},
		"answer":    {hudmodel.View{Visible: true, State: core.StateDone, AssistantMessage: "All set.", AssistantComplete: true}, "fazai status\nDone\nAll set."},
		"words":     {hudmodel.View{Visible: true, State: core.StateListening, Stable: "open the", Tentative: "browser"}, "fazai status\nListening…\nopen the browser"},
		"paused":    {hudmodel.View{Visible: true, State: core.StatePaused, Reason: "Mouse moved"}, "Mouse moved"},
		"error":     {hudmodel.View{Visible: true, State: core.StateError, Error: "Claude isn't running"}, "Claude isn't running"},
	} {
		got := layout.Spoken(layout.Present(c.v))
		if got != c.want && !(name == "paused" || name == "error") || !strings.HasSuffix(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
