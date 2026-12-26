//go:build darwin && cgo

package cocoa

import "testing"

// A view's settings are what keeps it under the HUD: read back from AppKit on windows that are
// never ordered in.
func TestHiddenViews(t *testing.T) {
	onMain(func() {
		p, err := NewPanel(nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer p.Close()
		hud := p.state().level
		for _, kind := range []ViewKind{ViewFull, ViewWindow, ViewPanel} {
			v, err := NewView(kind, ViewEvents{Allow: func(Input) bool { return true }, Pointer: func(Pointer) {}, Tell: func(ViewEvent) {}})
			if err != nil {
				t.Error(err)
				continue
			}
			if err := v.Open(Rect{X: 100, Y: 100, W: 500, H: 400}); err != nil {
				t.Error(err)
			}
			if err := v.Present(make([]byte, 40*20*4), 40, 20, Rect{X: 100, Y: 50, W: 20, H: 10}); err != nil {
				t.Error(err)
			}
			if err := v.Present(make([]byte, 4), 2, 2, Rect{}); err == nil {
				t.Error("a view took fewer pixels than it shows")
			}
			s := v.state()
			if s.visible || s.main || s.ignores || s.key != (kind != ViewPanel) || s.everywhere != (kind != ViewWindow) {
				t.Errorf("view %d: %+v", kind, s)
			}
			if s.level >= hud || s.level == StatusLevel {
				t.Errorf("view %d is at level %d, the HUD at %d", kind, s.level, hud)
			}
			if got, err := v.IgnoreMouse(true); err != nil || !got {
				t.Errorf("view %d still takes clicks: %v", kind, err)
			}
			w, h, scale := v.Size()
			if want := (kind == ViewWindow); (w == 500 && h == 400) != want || scale <= 0 {
				t.Errorf("view %d is %v×%v at %v", kind, w, h, scale)
			}
			v.Close()
			v.Close()
			if _, _, _, err := v.Show(false, false); err == nil {
				t.Error("a closed view was ordered")
			}
		}
		if len(views) != 0 {
			t.Error("a closed view still reports input")
		}
	})
}
