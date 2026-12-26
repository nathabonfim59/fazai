package winhud

import (
	"image/color"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

func TestLookFollowsTheThemeAndTheSystem(t *testing.T) {
	light, dark := systemLook{light: true}, systemLook{}
	for _, c := range []struct {
		theme core.Theme
		sys   systemLook
		want  look
	}{
		{core.ThemeSystem, light, lookLight},
		{core.ThemeSystem, dark, lookDark},
		{core.ThemeLight, dark, lookLight},
		{core.ThemeDark, light, lookDark},
		{core.ThemeSystem, systemLook{contrast: true}, lookContrast},
		{core.ThemeLight, systemLook{contrast: true}, lookContrast},
		{core.ThemeDark, systemLook{contrast: true, light: true}, lookContrast},
	} {
		if got := lookFor(c.theme, c.sys); got != c.want {
			t.Errorf("theme %q on %+v is %d, want %d", c.theme, c.sys, got, c.want)
		}
	}
}

func roleRatio(a, b style.RGB) float64 {
	n := func(c style.RGB) color.NRGBA { return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }
	return uitest.ContrastRatio(n(a), n(b))
}

func TestRolesCanBeRead(t *testing.T) {
	for name, r := range map[string]roles{"light": lightRoles, "dark": darkRoles} {
		for what, c := range map[string]struct {
			ink   style.RGB
			on    []style.RGB
			least float64
		}{
			"text":       {r.text, []style.RGB{r.window, r.face, r.hover, r.down}, 4.5},
			"field text": {r.fieldText, []style.RGB{r.field}, 4.5},
			"muted":      {r.muted, []style.RGB{r.window, r.field}, 4.5},
			"link":       {r.link, []style.RGB{r.window, r.down}, 4.5},
			"warn":       {r.warn, []style.RGB{r.window}, 4.5},
			"bad":        {r.bad, []style.RGB{r.window}, 4.5},
			"disabled":   {r.disabled, []style.RGB{r.window, r.face, r.field}, 3},
			// Parts of controls.
			"edge":      {r.edge, []style.RGB{r.window, r.field}, 3},
			"accent":    {r.accent, []style.RGB{r.window, r.field, r.face}, 3},
			"on accent": {r.onAccent, []style.RGB{r.accent}, 3},
			"thumb":     {r.thumb, []style.RGB{r.window}, 3},
		} {
			for _, on := range c.on {
				if got := roleRatio(c.ink, on); got < c.least {
					t.Errorf("%s: %s %s on %s is %.2f:1, want %.1f", name, what, c.ink.Hex(), on.Hex(), got, c.least)
				}
			}
		}
	}
}

func TestBarThumb(t *testing.T) {
	b := barView{all: 1000, page: 100}
	if at, size := b.thumb(500, 20); at != 0 || size != 50 {
		t.Errorf("at the top: %d, %d", at, size)
	}
	b.pos = 900
	if at, size := b.thumb(500, 20); at != 450 || size != 50 {
		t.Errorf("at the end: %d, %d", at, size)
	}
	if at, size := b.thumb(60, 20); at != 40 || size != 20 {
		t.Errorf("a short track: %d, %d", at, size)
	}
	for _, none := range []barView{{all: 100, page: 100}, {all: 50, page: 100}, {}} {
		if at, size := none.thumb(500, 20); at != 0 || size != 0 || none.posAt(500, 20, 10) != 0 {
			t.Errorf("%+v has a thumb at %d of %d", none, at, size)
		}
	}
	for pos := 0; pos <= 900; pos += 90 {
		b.pos = pos
		at, _ := b.thumb(500, 20)
		if got := b.posAt(500, 20, at); max(got-pos, pos-got) > 2 {
			t.Errorf("%d comes back as %d", pos, got)
		}
	}
	if b.posAt(500, 20, -50) != 0 || b.posAt(500, 20, 5000) != 900 {
		t.Error("a drag past the track leaves the range")
	}
}

func TestMarksShowTheirState(t *testing.T) {
	for _, radio := range []bool{false, true} {
		for _, r := range []roles{lightRoles, darkRoles} {
			var off, on canvas
			for _, c := range []*canvas{&off, &on} {
				if err := c.resize(28, 28); err != nil {
					t.Fatal(err)
				}
			}
			r.paintMark(&off, scale{dpi: 192}, radio, false, buttonState{})
			r.paintMark(&on, scale{dpi: 192}, radio, true, buttonState{})
			count := func(c *canvas, col style.RGB) (n int) {
				want := opaque(col)
				for i := 0; i < len(c.pix); i += 4 {
					if premul(c.pix[i:i+4]) == want {
						n++
					}
				}
				return n
			}
			if count(&off, r.accent) != 0 || count(&off, r.field) < 100 {
				t.Errorf("radio %t: an empty box is drawn as chosen", radio)
			}
			if count(&on, r.accent) < 200 || count(&on, r.onAccent) < 10 {
				t.Errorf("radio %t: a chosen box has no mark", radio)
			}
		}
	}
}

func TestHighContrastBeatsThePagesTheme(t *testing.T) {
	for _, light := range []bool{false, true} {
		theme := core.ThemeLight
		if light {
			theme = core.ThemeDark
		}
		n := &nativeView{st: &nativeStage{theme: theme, look: viewLook{light: light, contrast: true}}, view: core.View{Mode: core.ViewWindow}}
		if n.lightNow() != light {
			t.Errorf("%q beat high contrast", theme)
		}
	}
}

func TestMoreContrastKeepsTheTheme(t *testing.T) {
	for _, light := range []bool{false, true} { // the system's look
		for theme, want := range map[core.Theme]bool{core.ThemeLight: true, core.ThemeDark: false, core.ThemeSystem: light} {
			n := &nativeView{st: &nativeStage{theme: theme, look: viewLook{light: light, stronger: true}}, view: core.View{Mode: core.ViewWindow}}
			if got := n.lightNow(); got != want {
				t.Errorf("theme %q on a system with light %t: light %t", theme, light, got)
			}
		}
	}
}

func TestStrongerViewColors(t *testing.T) {
	for _, light := range []bool{false, true} {
		plain := colorsFor(light)
		c := plain.stronger(light)
		grounds := []style.RGB{c.base, c.card, c.hover}
		check := func(what string, ink, was style.RGB, on []style.RGB, least float64) {
			for _, g := range on {
				got := roleRatio(ink, g)
				if got < least {
					t.Errorf("light %t: %s %s on %s is %.2f:1, want %.1f", light, what, ink.Hex(), g.Hex(), got, least)
				}
				if before := roleRatio(was, g); got <= before {
					t.Errorf("light %t: %s on %s went from %.2f:1 to %.2f:1", light, what, g.Hex(), before, got)
				}
			}
		}
		check("text", c.text, plain.text, grounds, 4.5)
		check("muted", c.muted, plain.muted, grounds, 4.5)
		check("accent words", c.accentText, plain.accentText, grounds, 4.5)
		check("ok", c.ok, plain.ok, grounds, 4.5)
		check("warn", c.warn, plain.warn, grounds, 4.5)
		check("outline", c.hairline, plain.hairline, grounds, 3)
		check("a control's edge", c.edge, plain.edge, grounds, 3)
		check("what is chosen", c.accent, plain.accent, grounds, 3)
		check("a meter's bar on its track", c.accent, plain.accent, []style.RGB{c.hairline}, 3)
		for _, g := range []style.RGB{c.primary, c.primaryHover} {
			if got := roleRatio(c.primaryInk, g); got < 4.5 {
				t.Errorf("light %t: a main button's words on %s are %.2f:1", light, g.Hex(), got)
			}
		}
	}
}

func TestLinksCanBeReadInHighContrast(t *testing.T) {
	grey := func(v uint8) style.RGB { return style.RGB{R: v, G: v, B: v} }
	yellow := style.RGB{R: 0xff, G: 0xff}
	for name, c := range map[string]struct {
		link, face, text style.RGB
		own              bool // keeps its colour
	}{
		"yellow on black":           {yellow, grey(0), grey(255), true},
		"pale on a light button":    {grey(0xe0), grey(0xf5), grey(0), false},
		"yellow on a white button":  {yellow, grey(255), grey(0), false},
		"dark blue on a black face": {style.RGB{B: 0x9f}, grey(0), grey(255), false},
	} {
		r := roles{window: c.face, down: c.face, link: c.link, text: c.text}.readableLinks()
		if r.underline == c.own || c.own != (r.link == c.link) || !c.own && r.link != c.text {
			t.Errorf("%s: link %v, underlined %t", name, r.link, r.underline)
		}
		nrgba := func(c style.RGB) color.NRGBA { return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }
		if got := uitest.ContrastRatio(nrgba(r.link), nrgba(c.face)); got < 4.5 {
			t.Errorf("%s: %.2f:1", name, got)
		}
	}
}
