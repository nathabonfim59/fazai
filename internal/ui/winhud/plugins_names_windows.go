package winhud

import (
	"log/slog"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

// Names for assistive technology that differ from what a control shows, through Windows' dynamic
// annotation (IAccPropServices), which MSAA and UI Automation both read.

type accProp int

const (
	accName accProp = iota
	accValue
	accHint
)

var (
	clsidAccPropServices = windows.GUID{Data1: 0xb5f8350b, Data2: 0x0548, Data3: 0x48b1, Data4: [8]byte{0xa6, 0xee, 0x88, 0xbd, 0x00, 0xb4, 0xa5, 0xe7}}
	iidAccPropServices   = windows.GUID{Data1: 0x6e26e776, Data2: 0x04f0, Data3: 0x495d, Data4: [8]byte{0x80, 0xe4, 0x33, 0x30, 0x35, 0x2e, 0x31, 0x69}}
	accProps             = [...]windows.GUID{
		accName:  {Data1: 0x608d3df8, Data2: 0x8128, Data3: 0x4aa7, Data4: [8]byte{0xa4, 0x28, 0xf5, 0x5e, 0x49, 0x26, 0x72, 0x91}},
		accValue: {Data1: 0x123fe443, Data2: 0x211a, Data3: 0x4615, Data4: [8]byte{0x95, 0x27, 0xc4, 0x5a, 0x7e, 0x93, 0x71, 0x7a}},
		accHint:  {Data1: 0x4d48dfe4, Data2: 0xbd3f, Data3: 0x491f, Data4: [8]byte{0xa6, 0x48, 0x49, 0x2d, 0x6f, 0x20, 0xc5, 0x88}},
	}
)

const (
	accSetHwndPropStr = 7
	accClearHwndProps = 9
	objidClient       = 0xFFFFFFFC
)

type accKey struct {
	hwnd uintptr
	prop accProp
}

// accNames sets them for one window, on its thread. Where Windows can't, controls keep the names
// their text gives them.
type accNames struct {
	o     winsys.Object
	off   func()
	given map[accKey]string

	numbers map[accNumber]int32
}

func newAccNames() *accNames {
	n := &accNames{given: map[accKey]string{}, numbers: map[accNumber]int32{}, off: func() {}}
	// Apartment threaded, as a thread with windows should be.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(sFalse) {
		slog.Debug("winhud: names for assistive technology", "err", err)
		return n
	}
	n.off = windows.CoUninitialize
	o, err := winsys.CreateInstance(&clsidAccPropServices, &iidAccPropServices)
	if err != nil {
		slog.Debug("winhud: names for assistive technology", "err", err)
		return n
	}
	n.o = o
	return n
}

const sFalse = 1

func (n *accNames) set(hwnd uintptr, p accProp, text string) {
	key := accKey{hwnd, p}
	if old, ok := n.given[key]; n.o == 0 || old == text || (!ok && text == "") {
		return
	}
	s, err := windows.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", " "))
	if err != nil {
		return
	}
	n.given[key] = text
	// ABI: SetHwndPropStr(HWND, DWORD idObject, DWORD idChild, MSAAPROPID, LPCWSTR). The GUID is
	// passed by value: as a pointer to it on amd64, in two registers on arm64.
	id := accProps[p]
	var hr winsys.HRESULT
	if runtime.GOARCH == "arm64" {
		words := *(*[2]uint64)(unsafe.Pointer(&id))
		hr = winsys.Call(n.o, accSetHwndPropStr, hwnd, objidClient, 0, uintptr(words[0]), uintptr(words[1]), uintptr(unsafe.Pointer(s)))
	} else if runtime.GOARCH == "amd64" {
		hr = winsys.Call(n.o, accSetHwndPropStr, hwnd, objidClient, 0, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(s)))
	}
	runtime.KeepAlive(s)
	if err := hr.Err(); err != nil {
		slog.Debug("winhud: name a control", "err", err)
	}
}

// forget drops the names of a control about to be destroyed.
func (n *accNames) forget(hwnd uintptr) {
	for p := range accProps {
		key := accKey{hwnd, accProp(p)}
		if _, ok := n.given[key]; ok {
			delete(n.given, key)
			// ABI: ClearHwndProps(HWND, DWORD idObject, DWORD idChild, const MSAAPROPID*, int).
			winsys.Call(n.o, accClearHwndProps, hwnd, objidClient, 0, uintptr(unsafe.Pointer(&accProps[p])), 1)
		}
	}
	for _, prop := range []*windows.GUID{&propRole, &propLive} {
		key := accNumber{hwnd, *prop}
		if _, ok := n.numbers[key]; ok {
			delete(n.numbers, key)
			winsys.Call(n.o, accClearHwndProps, hwnd, objidClient, 0, uintptr(unsafe.Pointer(prop)), 1)
		}
	}
}

func (n *accNames) close() {
	hwnds := map[uintptr]bool{}
	for k := range n.given {
		hwnds[k.hwnd] = true
	}
	for k := range n.numbers {
		hwnds[k.hwnd] = true
	}
	for h := range hwnds {
		n.forget(h)
	}
	winsys.Release(n.o)
	n.o = 0
	n.off()
	n.off = func() {}
}
