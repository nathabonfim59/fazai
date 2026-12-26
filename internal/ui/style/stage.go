package style

import (
	_ "embed"
	"regexp"
	"strings"
	"sync"
)

// StageClass is the root class of every plugin view. Beside it the root carries one appearance
// (StageDark or StageLight) and one place (StageFull, StageWindow or StageCorner).
const (
	StageClass  = "fazai-stage"
	StageDark   = "fz-dark"
	StageLight  = "fz-light"
	StageFull   = "fz-full"
	StageWindow = "fz-window"
	StageCorner = "fz-corner"
)

// The classes inside a view that the main window does not have. ClassCard, ClassPrimary,
// ClassTabular, ClassOK and ClassWarn mean the same in both.
const (
	StagePlate     = "fz-plate"
	StageViewTitle = "fz-view-title"
	StageQuiet     = "fz-quiet"
	StageItemTitle = "fz-item-title"
	StageCaption   = "fz-caption"
	StageHeading   = "fz-heading"
	StageText      = "fz-text"
	StageCode      = "fz-code"
	StageFigure    = "fz-figure"
	StageDivider   = "fz-divider"
	StageAccent    = "fz-accent"
	StageMarked    = "fz-marked"
	StageThumb     = "fz-thumb"
	StageCardTitle = "fz-card-title"
	StageMessage   = "fz-message"
	StageRow       = "fz-row"
	StageBox       = "fz-box"
	StagePress     = "fz-press"
	StageButton    = "fz-button"
	StageMeter     = "fz-meter"
	StageNote      = "fz-note"
)

//go:embed fazai-stage.css
var stageCSSSource string

var stageTokenRe = regexp.MustCompile(`@st_[a-z_]+`)

// StageCSS is the stylesheet of plugin views, both appearances in one: they can be on screen
// together.
var StageCSS = sync.OnceValue(func() string {
	return buildStageCSS(false) + "\n" + buildStageCSS(true)
})

func buildStageCSS(light bool) string {
	colors := stageColors(light)
	root := "." + StageClass + "." + StageDark
	if light {
		root = "." + StageClass + "." + StageLight
	}
	return stageTokenRe.ReplaceAllStringFunc(stageCSSSource, func(m string) string {
		name := strings.TrimPrefix(m, "@st_")
		if name == "root" {
			return root
		}
		if c, ok := colors[name]; ok {
			return c.Hex()
		}
		return m // left for the test to catch
	})
}

func stageColors(light bool) map[string]RGB {
	p, primaryHover := Dark, HUDPrimaryHover
	accentText := mix(HUDFocus, Dark.Text, 0.3) // the accent as words on a card's gray
	if light {
		p, primaryHover, accentText = Light, Dark.Base, mix(HUDFocus, Dark.Base, 0.15)
	}
	return map[string]RGB{
		"base": p.Base, "card": p.Card, "hover": p.Hover, "hairline": p.Hairline, "edge": p.ChipEdge,
		"text": p.Text, "muted": p.Muted, "accent": HUDFocus, "accent_text": accentText,
		"primary": p.Text, "primary_hover": primaryHover, "primary_text": p.Base,
		"ok": p.OK, "warn": p.Warn,
	}
}
