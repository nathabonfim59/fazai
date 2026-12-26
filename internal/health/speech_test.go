package health

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

func TestSpeechResult(t *testing.T) {
	base := Report{Results: []Result{{Check: Hex, Required: true, Status: OK}}}
	prev := core.Health{Speech: "old", Browser: "live"}
	if h := base.Merge(prev); h.Speech != "old" {
		t.Errorf("a report without the check changed it: %q", h.Speech)
	}
	r := base.With(SpeechResult("Nothing is spoken"))
	if h := r.Merge(prev); h.Speech != "Nothing is spoken" || h.Browser != "live" {
		t.Errorf("health %+v", h)
	}
	if !r.Healthy() {
		t.Error("silent speech stops fazai from working")
	}
	if h := base.With(SpeechResult("")).Merge(prev); h.Speech != "" {
		t.Errorf("speech that works reports %q", h.Speech)
	}
	if len(base.Results) != 1 {
		t.Error("With changed its receiver")
	}
}
