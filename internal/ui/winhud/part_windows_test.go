//go:build windows

package winhud

import (
	"testing"
	"unsafe"
)

// A change to part of a window copies that part alone, and Windows takes it. The window is never
// shown.
func TestPartOfALayeredWindowIsUpdated(t *testing.T) {
	lockThread(t)
	if want := map[uintptr]uintptr{4: 40, 8: 80}[unsafe.Sizeof(uintptr(0))]; unsafe.Sizeof(updateLayeredInfo{}) != want {
		t.Fatalf("UPDATELAYEREDWINDOWINFO is %d bytes, want %d", unsafe.Sizeof(updateLayeredInfo{}), want)
	}
	w, err := newHUDWindow(rolePassive, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.destroy(); err != nil {
			t.Error(err)
		}
	})
	c := newTestCanvas(t, 32, 16)
	if err := w.present(c, 10, 20); err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), w.surf.d.pixels()...)
	for i := range c.pix {
		c.pix[i] ^= 0x55
	}
	part := pxRect{4, 2, 9, 7}
	if err := w.surf.updatePart(w.hwnd, c, 10, 20, part); err != nil {
		t.Fatal(err)
	}
	if err := flush(); err != nil {
		t.Fatal(err)
	}
	got := w.surf.d.pixels()
	for y := range c.h {
		for x := range c.w {
			want := before
			if x >= part.x0 && x < part.x1 && y >= part.y0 && y < part.y1 {
				want = c.pix
			}
			i := (y*c.w + x) * 4
			if [4]byte(got[i:i+4]) != [4]byte(want[i:i+4]) {
				t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, got[i:i+4], want[i:i+4])
			}
		}
	}
}

// Markers that dim an 8K screen are shown, and only Windows keeps their pixels then.
func TestALayerFillsAnEightKScreen(t *testing.T) {
	lockThread(t)
	w, err := newHUDWindow(rolePassive, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.destroy(); err != nil {
			t.Error(err)
		}
	})
	var c canvas
	if !c.resizeView(7680, 4320) {
		t.Fatal("8K refused")
	}
	if err := w.present(&c, 0, 0); err == nil {
		t.Error("a capsule's window took 8K")
	}
	w.surf.large = true
	if err := w.present(&c, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := w.trim(); err != nil || w.surf.d != nil {
		t.Errorf("after trim: %v, bitmap kept %t", err, w.surf.d != nil)
	}
	if err := w.present(newTestCanvas(t, 20, 20), 0, 0); err != nil {
		t.Errorf("a small drawing afterwards: %v", err)
	}
}
