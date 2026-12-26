//go:build windows

package winhud

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dib is a 32-bit top-down DIB section selected into its own memory device context. GDI owns
// the pixel memory; it stays put until close deletes the bitmap.
type dib struct {
	dc, bmp, old uintptr
	bits         unsafe.Pointer
	w, h, n      int
}

// newDIB makes a w×h DIB, within the canvas bounds. On any failure it frees what it made.
func newDIB(w, h int) (*dib, error) {
	n, err := canvasBytes(w, h)
	if err != nil {
		return nil, err
	}
	return makeDIB(w, h, n)
}

// makeDIB is newDIB for a size the caller checked; n is w*h*4.
func makeDIB(w, h, n int) (_ *dib, err error) {
	// ABI: CreateCompatibleDC(NULL) returns a memory DC compatible with the screen, freed by
	// DeleteDC.
	dc, lastErr := call(procCreateCompatibleDC, 0)
	if dc == 0 {
		return nil, failed("create memory device context", lastErr)
	}
	// d owns everything made so far; a failed return frees it through d.
	d := &dib{dc: dc, w: w, h: h, n: n}
	defer func() {
		if err != nil {
			err = errors.Join(err, d.close())
		}
	}()
	// The bounds keep w and h far inside a LONG.
	bi := bitmapInfo{size: bitmapInfoSize - 4, width: int32(w), height: -int32(h), planes: 1, bits: 32, compression: biRGB}
	var bits unsafe.Pointer
	// ABI: CreateDIBSection(HDC, const BITMAPINFO*, UINT usage, void** bits, HANDLE, DWORD)
	// returns an HBITMAP and stores the pixel address in bits; bi.size is the 40-byte header.
	// A negative height makes rows top-down; 32-bit rows need no padding (stride w*4).
	bmp, lastErr := call(procCreateDIBSection, dc, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	runtime.KeepAlive(&bi)
	runtime.KeepAlive(&bits)
	// d owns a bitmap Windows made even when it gave no pixels: the deferred close deletes it.
	d.bmp = bmp
	if bmp == 0 || bits == nil {
		return nil, failed("create bitmap", lastErr)
	}
	d.bits = bits
	// ABI: SelectObject(HDC, HGDIOBJ) returns the object it replaced, NULL or HGDI_ERROR on
	// failure.
	old, lastErr := call(procSelectObject, dc, bmp)
	if old == 0 || old == hgdiError {
		return nil, failed("select bitmap", lastErr)
	}
	d.old = old
	return d, nil
}

// pixels is the DIB's memory as a slice. Call flush first when GDI drew into it. The slice is
// valid until close and must not outlive the dib.
func (d *dib) pixels() []byte {
	// ABI: CreateDIBSection returned n = w*h*4 bytes of top-down BGRA at bits, valid until
	// DeleteObject.
	return unsafe.Slice((*byte)(d.bits), d.n)
}

// close frees the DIB and its DC once; later calls do nothing. The original object goes back
// into the DC first; the DC is deleted before the bitmap, so the bitmap is no longer selected
// anywhere when it is deleted even if putting the original back failed. Every failure is
// reported.
func (d *dib) close() error {
	if d == nil {
		return nil
	}
	var errs []error
	if d.old != 0 {
		if r, lastErr := call(procSelectObject, d.dc, d.old); r == 0 || r == hgdiError {
			errs = append(errs, failed("deselect bitmap", lastErr))
		}
	}
	if d.dc != 0 {
		if r, lastErr := call(procDeleteDC, d.dc); r == 0 {
			errs = append(errs, failed("delete memory device context", lastErr))
		}
	}
	if d.bmp != 0 {
		if r, lastErr := call(procDeleteObject, d.bmp); r == 0 {
			errs = append(errs, failed("delete bitmap", lastErr))
		}
	}
	*d = dib{}
	return errors.Join(errs...)
}

// layered presents canvases on a layered window. It keeps one DIB the size of the last frame
// and makes a new one only when the size changes. It belongs to the window's thread.
type layered struct {
	d *dib
	// large is for what may fill a screen, a plugin's view or the markers: its canvas has bounds
	// of its own.
	large bool
}

// present shows c as hwnd's whole content with its top-left at device (x, y) on the virtual
// desktop, per-pixel alpha from the premultiplied canvas.
func (l *layered) present(hwnd windows.HWND, c *canvas, x, y int) error {
	if c.w <= 0 || c.h <= 0 {
		return errors.New("winhud: nothing to present")
	}
	if err := l.ensure(c.w, c.h); err != nil {
		return err
	}
	px, err := int32Of(x)
	if err != nil {
		return err
	}
	py, err := int32Of(y)
	if err != nil {
		return err
	}
	// The DIB may still be read by an earlier batched call; flush before overwriting it.
	if err := flush(); err != nil {
		return err
	}
	copy(l.d.pixels(), c.pix)
	pos, sz, src := point{px, py}, size{int32(c.w), int32(c.h)}, point{}
	blend := blendFunction{op: acSrcOver, alpha: 0xff, format: acSrcAlpha}
	// ABI: UpdateLayeredWindow(HWND, HDC dst, POINT* pos, SIZE* size, HDC src, POINT* srcPos,
	// COLORREF key, BLENDFUNCTION* blend, DWORD flags) returns BOOL; a NULL dst DC uses the
	// default palette. The structs are Go memory kept alive across the call.
	r, lastErr := call(procUpdateLayeredWindow, uintptr(hwnd), 0, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&sz)),
		l.d.dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
	runtime.KeepAlive(&pos)
	runtime.KeepAlive(&sz)
	runtime.KeepAlive(&src)
	runtime.KeepAlive(&blend)
	if r == 0 {
		return failed("update layered window", lastErr)
	}
	return nil
}

// presentPart is present for a canvas of which only part changed since the last one: that part's
// rows are copied, and Windows composes no more than that. When that fails the whole is shown.
func (l *layered) presentPart(hwnd windows.HWND, c *canvas, x, y int, part pxRect) error {
	part = part.intersect(c.bounds())
	if l.d == nil || l.d.w != c.w || l.d.h != c.h || part.empty() || l.updatePart(hwnd, c, x, y, part) != nil {
		return l.present(hwnd, c, x, y)
	}
	return nil
}

func (l *layered) updatePart(hwnd windows.HWND, c *canvas, x, y int, part pxRect) error {
	px, err := int32Of(x)
	if err != nil {
		return err
	}
	py, err := int32Of(y)
	if err != nil {
		return err
	}
	// The DIB may still be read by an earlier batched call; flush before overwriting it.
	if err := flush(); err != nil {
		return err
	}
	to := l.d.pixels()
	for row := part.y0; row < part.y1; row++ {
		i, j := (row*c.w+part.x0)*4, (row*c.w+part.x1)*4
		copy(to[i:j], c.pix[i:j])
	}
	pos, sz, src := point{px, py}, size{int32(c.w), int32(c.h)}, point{}
	blend := blendFunction{op: acSrcOver, alpha: 0xff, format: acSrcAlpha}
	dirty := rect{int32(part.x0), int32(part.y0), int32(part.x1), int32(part.y1)}
	info := updateLayeredInfo{pos: &pos, sz: &sz, src: l.d.dc, srcPos: &src, blend: &blend, flags: ulwAlpha, dirty: &dirty}
	info.size = uint32(unsafe.Sizeof(info))
	// ABI: UpdateLayeredWindowIndirect(HWND, const UPDATELAYEREDWINDOWINFO*) returns BOOL. The
	// structure points at Go memory, pinned with it for the call; Windows keeps none of it.
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&pos)
	pin.Pin(&sz)
	pin.Pin(&src)
	pin.Pin(&blend)
	pin.Pin(&dirty)
	r, lastErr := call(procUpdateLayeredWindowIndirect, uintptr(hwnd), uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(&info)
	if r == 0 {
		return failed("update part of a layered window", lastErr)
	}
	return nil
}

// ensure keeps a w×h DIB, reusing the current one when it already has that size.
func (l *layered) ensure(w, h int) error {
	if l.d != nil && l.d.w == w && l.d.h == h {
		return nil
	}
	err := l.close()
	make := newDIB
	if l.large {
		make = func(w, h int) (*dib, error) { return makeDIB(w, h, w*h*4) }
	}
	d, nerr := make(w, h)
	if nerr != nil {
		return errors.Join(nerr, err)
	}
	l.d = d
	return err
}

// trim is close once Windows has read what it was given last.
func (l *layered) trim() error {
	if l.d == nil {
		return nil
	}
	return errors.Join(flush(), l.close())
}

// close frees the DIB; the layered window keeps the last content it was given.
func (l *layered) close() error {
	err := l.d.close()
	l.d = nil
	return err
}
