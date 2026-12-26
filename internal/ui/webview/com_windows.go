//go:build windows

package webview

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The little of COM that WebView2 needs, without cgo: calls through an object's table, and
// objects of fazai's with tables of Go callbacks. Every object WebView2 is given lives in a map
// here while it holds a reference, so the collector leaves it alone; Go's heap doesn't move.

const (
	sOK          = 0
	sFalse       = 1
	eNoInterface = 0x80004002
	eNotImpl     = 0x80004001
	eFail        = 0x80004005
	ePointer     = 0x80004003
)

var (
	iidUnknown          = windows.GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidStream           = windows.GUID{Data1: 0x0000000c, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidSequentialStream = windows.GUID{Data1: 0x0c733a30, Data2: 0x2a1c, Data3: 0x11ce, Data4: [8]byte{0xad, 0xe5, 0, 0xaa, 0, 0x44, 0x77, 0x3d}}
)

// hresult is a COM failure.
type hresult uint32

func (h hresult) Error() string { return fmt.Sprintf("0x%08X", uint32(h)) }

// at is the memory a pointer that Windows passed points to.
func at(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// object is a reference to a COM object, 0 for none.
type object uintptr

// do calls the method at place n of the object's table.
//
// ABI: every method takes the object first and returns an HRESULT. A pointer converted in the call
// itself is moved to the heap and kept alive: the object may call back into Go, which can move the
// stack under it.
//
//go:uintptrescapes
func (o object) do(n int, args ...uintptr) error {
	if o == 0 {
		return hresult(ePointer)
	}
	table := *(*uintptr)(at(uintptr(o)))
	fn := *(*uintptr)(at(table + uintptr(n)*unsafe.Sizeof(table)))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(o)}, args...)...)
	if int32(uint32(r)) < 0 {
		return hresult(uint32(r))
	}
	return nil
}

func (o object) addRef() {
	_ = o.do(1)
}

func (o *object) release() {
	if *o != 0 {
		_ = o.do(2)
		*o = 0
	}
}

// as asks for another interface of the object, which the caller releases.
func (o object) as(iid *windows.GUID) (object, error) {
	var out object
	err := o.do(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(iid)
	return out, err
}

// object calls a getter whose answer is an object, which the caller releases.
//
//go:uintptrescapes
func (o object) object(n int, args ...uintptr) (object, error) {
	out := onHeap[object]()
	err := o.do(n, append(args, uintptr(unsafe.Pointer(out)))...)
	runtime.KeepAlive(out)
	return *out, err
}

// onHeap is a new T that no stack holds, for a pointer that isn't converted in a call itself.
//
//go:noinline
func onHeap[T any]() *T { return new(T) }

func (o object) int32(n int) (int32, error) {
	var out int32
	err := o.do(n, uintptr(unsafe.Pointer(&out)))
	return out, err
}

func (o object) uint64(n int) (uint64, error) {
	var out uint64
	err := o.do(n, uintptr(unsafe.Pointer(&out)))
	return out, err
}

// text calls a getter whose answer is a string that the caller frees. fits is asked with its
// length first and may refuse it.
func (o object) text(n int, fits func(units int) bool) (string, error) {
	var p uintptr
	if err := o.do(n, uintptr(unsafe.Pointer(&p))); err != nil || p == 0 {
		return "", err
	}
	defer windows.CoTaskMemFree(at(p))
	units := 0
	for *(*uint16)(at(p + uintptr(units)*2)) != 0 {
		units++
	}
	if fits != nil && !fits(units) {
		return "", errRefused
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(at(p)), units)), nil
}

var errRefused = errors.New("refused")

func wide(s string) (*uint16, error) { return windows.UTF16PtrFromString(s) }

// textFor is a string handed to a caller that frees it.
func textFor(s string, out uintptr) uintptr {
	if out == 0 {
		return ePointer
	}
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return eFail
	}
	p, _, _ := procCoTaskMemAlloc.Call(uintptr(len(u) * 2))
	if p == 0 {
		return eFail
	}
	copy(unsafe.Slice((*uint16)(at(p)), len(u)), u)
	*(*uintptr)(at(out)) = p
	return sOK
}

// ---- Handlers ----

// handler is a callback object: every one WebView2 takes has a single method with two arguments
// after the object, an error and a result or a sender and what happened.
type handler struct {
	table *[4]uintptr
	iid   windows.GUID
	refs  int32
	fn    func(a, b uintptr)
}

var (
	comMu    sync.Mutex
	handlers = map[uintptr]*handler{}
	streams  = map[uintptr]*stream{}

	handlerTable = sync.OnceValue(func() *[4]uintptr {
		return &[4]uintptr{
			syscall.NewCallback(func(this, iid, out uintptr) uintptr {
				comMu.Lock()
				h := handlers[this]
				comMu.Unlock()
				if h == nil || out == 0 {
					return ePointer
				}
				want := *(*windows.GUID)(at(iid))
				if want != iidUnknown && want != h.iid {
					*(*uintptr)(at(out)) = 0
					return eNoInterface
				}
				handlerRef(this, 1)
				*(*uintptr)(at(out)) = this
				return sOK
			}),
			syscall.NewCallback(func(this uintptr) uintptr { return handlerRef(this, 1) }),
			syscall.NewCallback(func(this uintptr) uintptr { return handlerRef(this, -1) }),
			syscall.NewCallback(func(this, a, b uintptr) uintptr {
				comMu.Lock()
				h := handlers[this]
				comMu.Unlock()
				if h != nil {
					h.fn(a, b)
				}
				return sOK
			}),
		}
	})
)

func handlerRef(this uintptr, d int32) uintptr {
	comMu.Lock()
	defer comMu.Unlock()
	h := handlers[this]
	if h == nil {
		return 0
	}
	if h.refs += d; h.refs <= 0 {
		delete(handlers, this)
	}
	return uintptr(max(h.refs, 0))
}

// newHandler makes a callback with one reference, the caller's.
func newHandler(iid windows.GUID, fn func(a, b uintptr)) object {
	h := &handler{table: handlerTable(), iid: iid, refs: 1, fn: fn}
	p := uintptr(unsafe.Pointer(h))
	comMu.Lock()
	handlers[p] = h
	comMu.Unlock()
	return object(p)
}

// on registers fn for an event. The object holds the callback from then on.
func (o object) on(n int, iid windows.GUID, fn func(sender, args object)) error {
	h := newHandler(iid, func(a, b uintptr) { fn(object(a), object(b)) })
	defer h.release()
	var token int64
	return o.do(n, uintptr(h), uintptr(unsafe.Pointer(&token)))
}

// ---- Streams ----

// stream is an IStream that WebView2 reads an answer from, on a thread of its own.
type stream struct {
	table *[14]uintptr
	refs  int32
	mu    sync.Mutex
	r     io.ReadSeeker
	size  int64
	end   func()
}

var streamTable = sync.OnceValue(func() *[14]uintptr {
	no2 := syscall.NewCallback(func(_, _ uintptr) uintptr { return eNotImpl })
	no4 := syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return eNotImpl })
	no5 := syscall.NewCallback(func(_, _, _, _, _ uintptr) uintptr { return eNotImpl })
	return &[14]uintptr{
		syscall.NewCallback(func(this, iid, out uintptr) uintptr {
			if out == 0 {
				return ePointer
			}
			if want := *(*windows.GUID)(at(iid)); want != iidUnknown && want != iidStream && want != iidSequentialStream {
				*(*uintptr)(at(out)) = 0
				return eNoInterface
			}
			streamRef(this, 1)
			*(*uintptr)(at(out)) = this
			return sOK
		}),
		syscall.NewCallback(func(this uintptr) uintptr { return streamRef(this, 1) }),
		syscall.NewCallback(func(this uintptr) uintptr { return streamRef(this, -1) }),
		syscall.NewCallback(streamRead),
		no4, // Write
		syscall.NewCallback(streamSeek),
		no2, // SetSize
		no5, // CopyTo
		no2, // Commit
		syscall.NewCallback(func(_ uintptr) uintptr { return eNotImpl }), // Revert
		no4, // LockRegion
		no4, // UnlockRegion
		syscall.NewCallback(streamStat),
		no2, // Clone
	}
})

// statStg is STATSTG.
type statStg struct {
	name     uintptr
	kind     uint32
	size     uint64
	times    [3]windows.Filetime
	mode     uint32
	locks    uint32
	class    windows.GUID
	state    uint32
	reserved uint32
}

// streamStat says only that this is a stream and how long.
func streamStat(this, out, _ uintptr) uintptr {
	s := streamOf(this)
	if s == nil || out == 0 {
		return ePointer
	}
	*(*statStg)(at(out)) = statStg{kind: 2, size: uint64(s.size)}
	return sOK
}

func streamOf(this uintptr) *stream {
	comMu.Lock()
	defer comMu.Unlock()
	return streams[this]
}

func streamRef(this uintptr, d int32) uintptr {
	comMu.Lock()
	s := streams[this]
	if s == nil {
		comMu.Unlock()
		return 0
	}
	s.refs += d
	left := s.refs
	if left <= 0 {
		delete(streams, this)
	}
	comMu.Unlock()
	if left <= 0 && s.end != nil {
		s.end()
	}
	return uintptr(max(left, 0))
}

func streamRead(this, to, n, got uintptr) uintptr {
	s := streamOf(this)
	if s == nil || to == 0 {
		return ePointer
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	size := int(uint32(n))
	read, err := io.ReadFull(s.r, unsafe.Slice((*byte)(at(to)), size))
	if got != 0 {
		*(*uint32)(at(got)) = uint32(read)
	}
	switch {
	case err == nil:
		return sOK
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return sFalse
	}
	return eFail
}

func streamSeek(this, by, from, now uintptr) uintptr {
	s := streamOf(this)
	if s == nil {
		return ePointer
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pos, err := s.r.Seek(int64(by), int(uint32(from)))
	if err != nil {
		return eFail
	}
	if now != 0 {
		*(*uint64)(at(now)) = uint64(pos)
	}
	return sOK
}

// newStream makes a stream with one reference, the caller's. end runs once nobody reads it.
func newStream(r io.ReadSeeker, size int64, end func()) object {
	s := &stream{table: streamTable(), refs: 1, r: r, size: size, end: end}
	p := uintptr(unsafe.Pointer(s))
	comMu.Lock()
	streams[p] = s
	comMu.Unlock()
	return object(p)
}
