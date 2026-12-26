package winhud

import (
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

func TestMacEscWithoutTheKeyboard(t *testing.T) {
	m := newFakeMac()
	m.ss = append(m.ss, cocoa.Screen{Name: "display-2", Frame: cocoa.Rect{X: 1440, W: 1440, H: 900}, Visible: cocoa.Rect{X: 1440, W: 1440, H: 875}, Scale: 2, FPS: 60})
	h := newHUD(m, Options{})
	hand := &fakeEsc{}
	h.esc = func(notify func()) handWatch { hand.notify = notify; return hand }
	r := startMacRig(t, m, h, newMacCtl())
	v := r.showView(core.ViewFullscreen)
	esc := func(display int) {
		time.Sleep(3 * time.Millisecond)
		r.main(func() { v.key, m.inUse, hand.at = false, display, time.Now() })
		hand.notify()
		r.idle()
	}
	esc(1)
	r.main(func() {
		if v.closed {
			t.Error("an Esc for an app on another display closed the view")
		}
	})
	esc(0)
	r.until("the view closed", func() bool { return v.closed })
}
