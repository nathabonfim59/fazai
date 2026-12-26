package winhud

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A record of the input a window thread takes from its queue, for a live test that loses a click:
// what came, for which window, and whether the window's filter had a reason to drop it.

var (
	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
)

const (
	whGetMessage = 3
	traceKept    = 40
)

type tracedInput struct {
	at      time.Time
	m       msg
	clock   uint64 // the input clock as the message was taken
	since   uint64 // the window's last guard change
	guarded bool
	state   string
}

// ahead is how far the message's stamp is ahead of the clock it is said to come from.
func (i tracedInput) ahead() int { return max(0, int(int32(i.m.time-uint32(i.clock)))) }

func (i tracedInput) String() string {
	why := ""
	if i.guarded {
		why += ", a guard holds"
	}
	if stampTime(i.clock, i.m.time) <= i.since {
		why += ", DROPPED as older than the last guard change"
	}
	return fmt.Sprintf("%s message %#x to %#x wParam %#x at (%d, %d), stamped %+d ms from the clock, last guard change %d ms ago%s; %s",
		i.at.Format("05.000"), i.m.message, i.m.hwnd, i.m.wParam, int16(uint16(i.m.lParam)), int16(uint16(i.m.lParam>>16)),
		int32(i.m.time-uint32(i.clock)), i.clock-i.since, why, i.state)
}

type inputTrace struct {
	since   func() uint64
	guarded func() bool
	state   func() string // of the window, on its thread, before it sees the message

	mu       sync.Mutex
	last     []tracedInput
	seen     int
	future   int
	furthest int
}

// theTrace is the one in use: Windows gives a hook no context, and live tests run one at a time.
var (
	theTrace     *inputTrace
	theTraceMu   sync.Mutex
	traceMessage = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(code, removed, lp uintptr) uintptr {
			if int32(code) >= 0 && removed == pmRemove {
				theTraceMu.Lock()
				tr := theTrace
				theTraceMu.Unlock()
				if m := (*msg)(pointerOf(lp)); tr != nil && isInput(m.message) {
					tr.take(*m)
				}
			}
			r, _ := call(procCallNextHookEx, 0, code, removed, lp)
			return r
		})
	})
)

func (tr *inputTrace) take(m msg) {
	i := tracedInput{at: time.Now(), m: m, clock: bootMillis(), since: tr.since(), guarded: tr.guarded()}
	if m.message != wmMouseMove {
		i.state = tr.state()
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.seen++
	if a := i.ahead(); a > 0 {
		tr.future++
		tr.furthest = max(tr.furthest, a)
	}
	// Of a glide only its last move says anything.
	if n := len(tr.last); n > 0 && m.message == wmMouseMove && tr.last[n-1].m.message == wmMouseMove {
		tr.last = tr.last[:n-1]
	}
	if tr.last = append(tr.last, i); len(tr.last) > traceKept {
		tr.last = tr.last[len(tr.last)-traceKept:]
	}
}

// recent is the input since from, a line each, with what is under the pointer now.
func (tr *inputTrace) recent(from time.Time) string {
	var p point
	call(procGetCursorPos, uintptr(unsafe.Pointer(&p)))
	runtime.KeepAlive(&p)
	// ABI: WindowFromPoint(POINT) takes the 8-byte struct by value in one register.
	under, _ := call(procWindowFromPoint, uintptr(uint32(p.x))|uintptr(uint32(p.y))<<32)
	var b strings.Builder
	fmt.Fprintf(&b, "the pointer is at (%d, %d) over %s; in front is %s; input taken:", p.x, p.y, windowSaid(under), windowSaid(uintptr(windows.GetForegroundWindow())))
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, i := range tr.last {
		if !i.at.Before(from) {
			b.WriteString("\n  " + i.String())
		}
	}
	return b.String()
}

func windowSaid(h uintptr) string {
	class := make([]uint16, 64)
	n, _ := windows.GetClassName(windows.HWND(h), &class[0], int32(len(class)))
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	return fmt.Sprintf("%#x (%s, ours: %t)", h, windows.UTF16ToString(class[:max(0, n)]), pid == windows.GetCurrentProcessId())
}

// traceInput records the input of the thread that on runs functions on, until the test ends. It says
// how the stamps compare to the clock, and after a failure what came last.
func traceInput(t *testing.T, on func(func()), since func() uint64, guarded func() bool, state func() string) *inputTrace {
	t.Helper()
	tr := &inputTrace{since: since, guarded: guarded, state: state}
	theTraceMu.Lock()
	theTrace = tr
	theTraceMu.Unlock()
	var hook uintptr
	var err error
	on(func() {
		// ABI: SetWindowsHookExW(int, HOOKPROC, HINSTANCE, DWORD thread). A hook on a thread of this
		// process needs no module.
		hook, err = call(procSetWindowsHookExW, whGetMessage, traceMessage(), 0, uintptr(windows.GetCurrentThreadId()))
	})
	if hook == 0 {
		t.Fatalf("trace the input: %v", err)
	}
	t.Cleanup(func() {
		call(procUnhookWindowsHookEx, hook)
		theTraceMu.Lock()
		theTrace = nil
		theTraceMu.Unlock()
		tr.mu.Lock()
		t.Logf("of %d input messages %d were stamped ahead of the clock, by at most %d ms", tr.seen, tr.future, tr.furthest)
		tr.mu.Unlock()
		if t.Failed() {
			t.Log(tr.recent(time.Time{}))
		}
	})
	return tr
}

// traced is what a press on the transcript depends on.
func (w *convsWindow) traced() string {
	if w.form == nil || w.winStory == nil {
		return "no page"
	}
	var p point
	call(procGetCursorPos, uintptr(unsafe.Pointer(&p)))
	runtime.KeepAlive(&p)
	r := windowRect(w.winStory.hwnd)
	in := clientSize(w.winStory.hwnd)
	edge := (int(r.right-r.left) - in.w) / 2
	at := w.at(uintptr(uint16(p.x-r.left-int32(edge))) | uintptr(uint16(p.y-r.top-int32(edge)))<<16)
	sel := w.selection()
	return fmt.Sprintf("transcript %#x: under the pointer character %d, link %t; pressed at %d; selection %d to %d; focus %d",
		w.winStory.hwnd, at, w.pane.IsLink(at), w.pressed.char, sel.from, sel.to, w.focused())
}
