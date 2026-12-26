package style

import (
	"regexp"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

var cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)

// Views share a display with the window and the HUD, so no rule may reach outside them, and each
// token has to be a color.
func TestStageCSSIsScoped(t *testing.T) {
	css := cssComment.ReplaceAllString(StageCSS(), "")
	if i := strings.Index(css, "@"); i >= 0 {
		t.Errorf("a token is left: %.40q", css[i:])
	}
	rules := strings.Split(css, "}")
	for _, r := range rules[:len(rules)-1] {
		sel, _, ok := strings.Cut(r, "{")
		if !ok {
			t.Fatalf("no rule in %q", r)
		}
		for _, s := range strings.Split(sel, ",") {
			if s = strings.TrimSpace(s); !strings.HasPrefix(s, "."+StageClass+".") {
				t.Errorf("unscoped selector %q", s)
			}
		}
	}
}

func TestStageContrast(t *testing.T) {
	for _, light := range []bool{false, true} {
		c := stageColors(light)
		for _, p := range [][2]string{{"text", "base"}, {"text", "card"}, {"text", "hover"}, {"muted", "base"}, {"muted", "card"},
			{"accent_text", "base"}, {"accent_text", "card"}, {"ok", "card"}, {"warn", "card"},
			{"primary_text", "primary"}, {"primary_text", "primary_hover"}} {
			if r := uitest.ContrastRatio(nrgba(c[p[0]]), nrgba(c[p[1]])); r < uitest.MinTextContrast {
				t.Errorf("light %v: %s on %s is %.2f:1", light, p[0], p[1], r)
			}
		}
		if r := uitest.ContrastRatio(nrgba(c["accent"]), nrgba(c["base"])); r < uitest.MinComponentContrast {
			t.Errorf("light %v: the accent is %.2f:1", light, r)
		}
	}
}
