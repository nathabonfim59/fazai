// Package icon holds the line icons of the capsule and the window. They are drawn here, not
// taken from the icon theme, so every icon has the same weight whatever the desktop uses.
package icon

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Icon is an outline on a Grid by Grid field, as a list of words: "M x y" moves, "L x y" draws
// a line, "C x y r" a circle, "A x y r from to" an arc in degrees (0 is right, 90 is down)
// joined to the point before it, and "R x y w h r" a rounded box.
type Icon string

// Grid is the side of the field the icons are drawn on, and Stroke their line width at 16 px.
const (
	Grid   = 24
	Stroke = 1.5
)

const (
	Chat      Icon = "M 8 18 L 4 21 L 4 6 A 6 6 2 180 270 L 18 4 A 18 6 2 270 360 L 20 16 A 18 16 2 0 90 L 8 18 M 8 9 L 16 9 M 8 13 L 13 13"
	Sliders   Icon = "M 3 6 L 10 6 M 14 6 L 21 6 M 14 4 L 14 8 M 3 12 L 7 12 M 7 10 L 7 14 M 11 12 L 21 12 M 3 18 L 13 18 M 17 18 L 21 18 M 17 16 L 17 20"
	Checklist Icon = "M 3 6 L 5 8 L 8.5 4 M 3 16 L 5 18 L 8.5 14 M 12 6 L 21 6 M 12 16 L 21 16 M 12 11 L 18 11"
	Trash     Icon = "M 4 6 L 20 6 M 9 6 L 9 3.5 L 15 3.5 L 15 6 M 6 6 L 7 20.5 L 17 20.5 L 18 6 M 10 10.5 L 10 16.5 M 14 10.5 L 14 16.5"
	Check     Icon = "M 5 12.5 L 10 17.5 L 19.5 7"
	Cross     Icon = "M 6 6 L 18 18 M 18 6 L 6 18"
	Done      Icon = "C 12 12 9 M 8 12.5 L 11 15.5 L 16.2 9"
	Failed    Icon = "C 12 12 9 M 12 7.5 L 12 13 M 12 16.3 L 12 16.4"
	Denied    Icon = "C 12 12 9 M 5.8 5.8 L 18.2 18.2"
	Pending   Icon = "C 12 12 5"
	Warn      Icon = "M 12 4 L 21 20 L 3 20 L 12 4 M 12 10 L 12 14.5 M 12 17.1 L 12 17.2"
	Info      Icon = "C 12 12 9 M 12 11 L 12 16.5 M 12 7.7 L 12 7.8"
	Pause     Icon = "C 12 12 9 M 9.8 9 L 9.8 15 M 14.2 9 L 14.2 15"
	Hand      Icon = "M 7.5 13 L 7.5 6.5 A 9 6.5 1.5 180 360 L 10.5 11.5 M 10.5 5 A 12 5 1.5 180 360 L 13.5 11.5 M 13.5 6.5 A 15 6.5 1.5 180 360 L 16.5 12 M 16.5 9.5 A 18 9.5 1.5 180 360 L 19.5 15 A 13.5 15 6 0 90 L 12 21 L 9 19.5 L 4 14.5 A 5.2 13.4 1.6 130 330"
	Bolt      Icon = "M 13 3 L 5 14 L 11.5 14 L 11 21 L 19 10 L 12.5 10 L 13 3"
	Pencil    Icon = "M 4 20 L 5 15.5 L 16 4.5 L 19.5 8 L 8.5 19 L 4 20 M 13.5 7 L 17 10.5"
	Agent     Icon = "M 12 3 L 14 10 L 21 12 L 14 14 L 12 21 L 10 14 L 3 12 L 10 10 L 12 3"
	Effort    Icon = "M 4.6 18.5 A 12 13 9 143 397 M 12 13 L 16 8.5 M 11.95 13 L 12.05 13"
	Shield    Icon = "M 12 3 L 20 6 L 20 12 A 12 12 8 0 40 L 12 21 L 5.8 17.1 A 12 12 8 140 180 L 4 6 L 12 3 M 8.5 11.5 L 11 14 L 15.5 9"
	Mouse     Icon = "R 6 3 12 18 6 M 12 7 L 12 11"
	Mic       Icon = "R 9 3 6 11 3 M 5.5 11 L 5.5 11.5 A 12 11.5 6.5 180 0 M 12 18 L 12 21 M 8.5 21 L 15.5 21"
	Sound     Icon = "M 4 9.5 L 7.5 9.5 L 12 5.5 L 12 18.5 L 7.5 14.5 L 4 14.5 L 4 9.5 M 15.06 9.43 A 12 12 4 320 400 M 17.3 6.7 A 12 12 7.5 315 405"
	Clock     Icon = "C 12 12 9 M 12 7 L 12 12 L 15.5 14"
	Pointer   Icon = "M 10 10 L 20.5 14 L 15.7 15.7 L 14 20.5 L 10 10 M 4 4 L 6 6 M 9 2.5 L 9 5 M 2.5 9 L 5 9"
	Edge      Icon = "R 3 4 18 16 2 M 8 8 L 16 8"
	Moon      Icon = "M 20.95 12.89 A 12 12 9 5.7 264.3 M 20.95 12.89 A 16.5 7.5 7 50.5 219.5"
	Plug      Icon = "M 9 3 L 9 8 M 15 3 L 15 8 M 6 8 L 18 8 L 18 11 A 12 11 6 0 180 L 6 8 M 12 17 L 12 21"
	Left      Icon = "M 14.5 5.5 L 8 12 L 14.5 18.5"
	Right     Icon = "M 9.5 5.5 L 16 12 L 9.5 18.5"
	Down      Icon = "M 5.5 9.5 L 12 16 L 18.5 9.5"
	Picture   Icon = "R 3 5 18 14 2 C 8.5 10 1.5 M 4 17 L 10 13 L 13 15.5 L 16.5 12 L 20 15.5"
)

// All is every icon by name, for the tests.
var All = map[string]Icon{
	"chat": Chat, "sliders": Sliders, "checklist": Checklist, "trash": Trash, "check": Check,
	"cross": Cross, "done": Done, "failed": Failed, "denied": Denied, "pending": Pending,
	"warn": Warn, "info": Info, "pause": Pause, "hand": Hand, "bolt": Bolt, "pencil": Pencil,
	"agent": Agent, "effort": Effort, "shield": Shield, "mouse": Mouse, "mic": Mic,
	"clock": Clock, "pointer": Pointer, "edge": Edge, "moon": Moon,
	"plug": Plug, "left": Left, "right": Right, "down": Down, "picture": Picture,
}

// Pen takes an outline. A cairo context is one.
type Pen interface {
	MoveTo(x, y float64)
	LineTo(x, y float64)
	Arc(xc, yc, radius, angle1, angle2 float64)
	ClosePath()
	NewSubPath()
}

// Trace draws the icon's outline on p, scaled to a size by size box at x, y.
func (i Icon) Trace(p Pen, x, y, size float64) error {
	k := size / Grid
	px := func(v float64) float64 { return x + v*k }
	py := func(v float64) float64 { return y + v*k }
	args := map[string]int{"M": 2, "L": 2, "C": 3, "A": 5, "R": 5}
	words := strings.Fields(string(i))
	for len(words) > 0 {
		op := words[0]
		n, ok := args[op]
		if !ok {
			return fmt.Errorf("icon: unknown command %q", op)
		}
		if len(words) < 1+n {
			return fmt.Errorf("icon: %q needs %d numbers", op, n)
		}
		var v [5]float64
		for j := range n {
			f, err := strconv.ParseFloat(words[1+j], 64)
			if err != nil {
				return fmt.Errorf("icon: %q: %w", op, err)
			}
			v[j] = f
		}
		words = words[1+n:]
		switch op {
		case "M":
			p.MoveTo(px(v[0]), py(v[1]))
		case "L":
			p.LineTo(px(v[0]), py(v[1]))
		case "C":
			p.NewSubPath()
			p.Arc(px(v[0]), py(v[1]), v[2]*k, 0, 2*math.Pi)
			p.ClosePath()
		case "A":
			p.Arc(px(v[0]), py(v[1]), v[2]*k, rad(v[3]), rad(v[4]))
		case "R":
			l, t, r, b, c := v[0], v[1], v[0]+v[2], v[1]+v[3], v[4]
			p.NewSubPath()
			p.Arc(px(r-c), py(t+c), c*k, rad(-90), rad(0))
			p.Arc(px(r-c), py(b-c), c*k, rad(0), rad(90))
			p.Arc(px(l+c), py(b-c), c*k, rad(90), rad(180))
			p.Arc(px(l+c), py(t+c), c*k, rad(180), rad(270))
			p.ClosePath()
		}
	}
	return nil
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }
