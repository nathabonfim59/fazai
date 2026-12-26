//go:build windows

package webview

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// sync1 is sync.OnceValue, named for what it is used for: Windows gives a program few callbacks,
// so each is made once.
func sync1(fn func() uintptr) func() uintptr { return sync.OnceValue(fn) }

// What WebView2 starts with: two objects that answer the same every time, so one of each serves
// every page and none is ever freed. An object has one table for each of its interfaces.

var settingsFaces = []*windows.GUID{
	&iidEnvironmentOptions, &iidEnvironmentOptions2, &iidEnvironmentOptions3, &iidEnvironmentOptions4, &iidEnvironmentOptions5, &iidEnvironmentOptions6,
}

type constObject struct {
	tables [6]uintptr // the object's memory: pointers to its tables
	keep   [][]uintptr
	iids   []*windows.GUID
}

var constObjects = map[uintptr]*constObject{} // by each interface's address; under comMu

// newConst makes an object of tables, whose first three places are filled in.
func newConst(iids []*windows.GUID, tables [][]uintptr) *constObject {
	c := &constObject{keep: tables, iids: iids}
	one := syscall.NewCallback(func(uintptr) uintptr { return 1 })
	ask := syscall.NewCallback(constQuery)
	comMu.Lock()
	defer comMu.Unlock()
	for i, t := range tables {
		t[0], t[1], t[2] = ask, one, one
		c.tables[i] = uintptr(unsafe.Pointer(&t[0]))
		constObjects[uintptr(unsafe.Pointer(&c.tables[i]))] = c
	}
	return c
}

func constQuery(this, iid, out uintptr) uintptr {
	comMu.Lock()
	c := constObjects[this]
	comMu.Unlock()
	if c == nil || out == 0 {
		return ePointer
	}
	want := *(*windows.GUID)(at(iid))
	for i, id := range c.iids {
		if want == *id || i == 0 && want == iidUnknown {
			*(*uintptr)(at(out)) = uintptr(unsafe.Pointer(&c.tables[i]))
			return sOK
		}
	}
	*(*uintptr)(at(out)) = 0
	return eNoInterface
}

// moreArguments is for live tests on a system that lacks part of Windows' graphics. Only the
// linker sets it: -ldflags "-X …/webview.moreArguments=--disable-gpu".
var moreArguments string

func says(s string) uintptr {
	return syscall.NewCallback(func(_, out uintptr) uintptr { return textFor(s, out) })
}

func answers(on uint32) uintptr {
	return syscall.NewCallback(func(_, out uintptr) uintptr {
		if out == 0 {
			return ePointer
		}
		*(*uint32)(at(out)) = on
		return sOK
	})
}

var settings = sync.OnceValue(func() *uintptr {
	put := syscall.NewCallback(func(_, _ uintptr) uintptr { return eNotImpl })
	putMany := syscall.NewCallback(func(_, _, _ uintptr) uintptr { return eNotImpl })
	yes, no := answers(1), answers(0)
	none := syscall.NewCallback(func(_, out uintptr) uintptr {
		if out == 0 {
			return ePointer
		}
		*(*uintptr)(at(out)) = 0
		return sOK
	})
	scheme := newConst([]*windows.GUID{&iidCustomSchemeRegistration}, [][]uintptr{{
		0, 0, 0,
		says(page.Scheme),
		yes, put, // treated as secure
		syscall.NewCallback(func(_, count, list uintptr) uintptr { // no other origin may ask for it
			if count == 0 || list == 0 {
				return ePointer
			}
			*(*uint32)(at(count)), *(*uintptr)(at(list)) = 0, 0
			return sOK
		}),
		putMany,
		yes, put, // its addresses have a host
	}})
	c := newConst(settingsFaces, [][]uintptr{
		{
			0, 0, 0,
			says(arguments + " " + moreArguments), put,
			none, put, // the system's language
			says("125.0.2535.41"), put, // the oldest runtime that will do
			no, put, // no signing in with the user's account
		},
		{0, 0, 0, yes, put}, // the folder is this browser's alone
		{0, 0, 0, yes, put}, // crashes aren't sent to Microsoft
		{
			0, 0, 0,
			syscall.NewCallback(func(_, count, list uintptr) uintptr {
				if count == 0 || list == 0 {
					return ePointer
				}
				p, _, _ := procCoTaskMemAlloc.Call(unsafe.Sizeof(uintptr(0)))
				if p == 0 {
					return eFail
				}
				*(*uintptr)(at(p)) = uintptr(unsafe.Pointer(&scheme.tables[0]))
				*(*uint32)(at(count)), *(*uintptr)(at(list)) = 1, p
				return sOK
			}),
			putMany,
		},
		{0, 0, 0, no, put}, // tracking prevention needs lists from the network
		{0, 0, 0, no, put}, // no extensions
	})
	return &c.tables[0]
})
