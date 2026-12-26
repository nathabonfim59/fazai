//go:build windows

package winhud

import (
	"context"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/winsys/wintest"
)

// processCPU is the time all of this process's threads have run so far.
func processCPU(t *testing.T) time.Duration {
	t.Helper()
	var made, ended, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &made, &ended, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	ticks := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100 // of 100 ns
}

// steadyCore is the scripted core held at one state. While it listens it hears as Hex does: a level
// every 50 ms and words twice a second.
type steadyCore struct{ *fake.Controller }

func (c steadyCore) Subscribe() (<-chan core.Event, func()) {
	in, stop := c.Controller.Subscribe()
	out := make(chan core.Event, 64)
	go func() {
		defer close(out)
		var state core.Event
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		words := ""
		for n := 0; ; {
			select {
			case ev, ok := <-in:
				if !ok {
					return
				}
				if ev.Kind == core.EvState {
					state, words = ev, ""
				}
				out <- ev
			case <-tick.C:
				if state.State != core.StateListening {
					continue
				}
				n++
				ev := core.Event{Kind: core.EvLevel, Level: 0.3 + 0.25*float64(n%3), Conversation: state.Conversation, Turn: state.Turn}
				if n%10 == 0 {
					words += "word "
					ev.Kind, ev.Text = core.EvPartial, words
				}
				select {
				case out <- ev:
				default: // the HUD is gone or behind
				}
			}
		}
	}()
	return out, stop
}

// countedWindow is the capsule's window, counting its pictures. Without them a low figure could just
// mean that nothing moved.
type countedWindow struct {
	*hudWindow
	pictures int
}

func (w *countedWindow) present(c *canvas, x, y int) error {
	w.pictures++
	return w.hudWindow.present(c, x, y)
}

func (w *countedWindow) presentPart(c *canvas, x, y int, part pxRect) error {
	w.pictures++
	return w.hudWindow.presentPart(c, x, y, part)
}

// TestLiveCPU prints what the moving capsule costs and holds it to nothing: under Wine much of it
// is Wine's own drawing, so only a real Windows can tell. The process holds the HUD and the scripted
// core, no more.
func TestLiveCPU(t *testing.T) {
	wintest.RequireLiveInput(t)
	if err := win32.EnableDPIAwareness(); err != nil {
		t.Fatal(err)
	}
	h := New()
	if h.ovErr != nil {
		t.Fatal(h.ovErr)
	}
	fc := fake.New()
	fc.Speed = 100 // nothing of the script comes by itself
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- h.Run(ctx, steadyCore{fc}) }()
	t.Cleanup(func() {
		fc.Cancel()
		cancel()
		select {
		case err := <-errc:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Run did not return")
		}
	})
	until := func(s core.State) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			state, on := core.State(""), false
			onHUDThread(t, h, func() {
				state, on = h.loop.model.View().State, h.loop.ov.onScreen(h.loop.passive.ref)
			})
			if state == s && on {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("the capsule never showed %s", s)
			}
		}
	}
	seen := &countedWindow{}
	onHUDThread(t, h, func() {
		seen.hudWindow = h.loop.passive.ops.(*hudWindow)
		h.loop.passive.ops = seen
	})
	pictures := func() (n int) {
		onHUDThread(t, h, func() { n = seen.pictures })
		return n
	}
	const span = 5 * time.Second
	measure := func(name string) {
		time.Sleep(time.Second) // it has grown to its size
		drawn, from, start := pictures(), processCPU(t), time.Now()
		time.Sleep(span)
		used, took := processCPU(t)-from, time.Since(start)
		drawn = pictures() - drawn
		t.Logf("CPU while %s: %v in %v, %.1f%% of one core (%d cores), %d pictures drawn", name, used.Round(time.Millisecond),
			took.Round(time.Millisecond), 100*used.Seconds()/took.Seconds(), runtime.NumCPU(), drawn)
	}

	fc.Listen()
	until(core.StateListening)
	measure("listening")
	fc.Cancel()
	fc.Submit("star it")
	until(core.StateThinking)
	measure("thinking")
}
