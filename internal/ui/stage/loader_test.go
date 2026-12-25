//go:build linux

package stage

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

// loadRig runs a loader with fake decodes and a main loop the test pumps.
type loadRig struct {
	*loader
	t     *testing.T
	calls chan func()

	mu      sync.Mutex
	decoded []string
	stamps  map[string]stamp
	arrived []string
}

func newLoadRig(t *testing.T) *loadRig {
	r := &loadRig{t: t, calls: make(chan func(), 100), stamps: make(map[string]stamp)}
	r.loader = newLoader(func(fn func()) bool { r.calls <- fn; return true }, func(k imageKey) { r.arrived = append(r.arrived, k.path) })
	r.decode = func(k imageKey) *picture {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.decoded = append(r.decoded, k.path)
		return &picture{w: k.w, h: k.h, stamp: r.stamps[k.path]}
	}
	r.stat = func(p string) (stamp, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.stamps[p], nil
	}
	t.Cleanup(func() { r.close(); r.wg.Wait() })
	return r
}

// pump runs what the workers posted until they have been quiet for a while.
func (r *loadRig) pump() {
	for {
		select {
		case fn := <-r.calls:
			fn()
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

func (r *loadRig) took() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.decoded
	r.decoded = nil
	slices.Sort(d)
	return d
}

func keys(names ...string) []imageKey {
	var out []imageKey
	for _, n := range names {
		out = append(out, imageKey{n, 10, 10})
	}
	return out
}

func TestLoaderReadsWhatIsWantedOnce(t *testing.T) {
	r := newLoadRig(t)
	r.start()
	r.want("view", keys("a", "b"))
	r.pump()
	r.want("view", keys("b", "c", "a"))
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("decoded %v, want each once", got)
	}
	for _, k := range keys("a", "b", "c") {
		if r.get(k) == nil {
			t.Errorf("%s isn't there", k.path)
		}
	}
	r.want("view", nil)
	if r.get(keys("a")[0]) != nil {
		t.Error("a closed view left an image behind")
	}
}

func TestLoaderKeepsToItsBudget(t *testing.T) {
	r := newLoadRig(t)
	r.budget = 2 * 400
	r.start()
	r.want("view", keys("a", "b", "c", "d"))
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("decoded %v, want only what fits", got)
	}
	r.want("view", keys("d", "c"))
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"c", "d"}) {
		t.Errorf("decoded %v after moving on", got)
	}
	if r.get(keys("a")[0]) != nil || r.get(keys("d")[0]) == nil {
		t.Error("the old images weren't the ones to go")
	}
	// One larger than everything allowed is still shown.
	big := imageKey{"big", 1000, 1000}
	r.want("view", []imageKey{big})
	r.pump()
	if r.get(big) == nil {
		t.Error("the image on screen was dropped for its size")
	}
}

func TestLoaderRefreshReadsChangedFilesOnly(t *testing.T) {
	r := newLoadRig(t)
	r.start()
	r.want("view", keys("a", "b"))
	r.pump()
	r.took()
	r.mu.Lock()
	r.stamps["b"] = stamp{size: 7}
	r.mu.Unlock()
	r.refresh()
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"b"}) {
		t.Errorf("decoded %v again, want only the changed one", got)
	}
}

func TestLoaderCloseEndsTheWorkers(t *testing.T) {
	r := newLoadRig(t)
	r.start()
	r.want("view", keys("a"))
	r.pump()
	r.close()
	done := make(chan struct{})
	go func() { r.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the workers are still there")
	}
	r.want("view", keys("b")) // nothing happens
	r.pump()
}

func TestDecodeScales(t *testing.T) {
	p := write(t, "a.png", encoded(t, formatPNG, 400, 200))
	for _, c := range []struct{ boxW, boxH, w, h int }{{100, 100, 100, 50}, {800, 800, 400, 200}} {
		pic := decodeImage(imageKey{p, c.boxW, c.boxH})
		if pic.err != nil || pic.w != c.w || pic.h != c.h || pic.ratio != 2 || pic.small {
			t.Errorf("in %dx%d: %dx%d ratio %v small %v, %v; want %dx%d", c.boxW, c.boxH, pic.w, pic.h, pic.ratio, pic.small, pic.err, c.w, c.h)
		}
		pic.release()
	}
	tiny := decodeImage(imageKey{write(t, "t.png", encoded(t, formatPNG, 10, 10)), 800, 800})
	if !tiny.small || tiny.w != 10*maxEnlarge {
		t.Errorf("a tiny image is %dx%d, small %v", tiny.w, tiny.h, tiny.small)
	}
	tiny.release()
	if pic := decodeImage(imageKey{write(t, "b.png", encoded(t, formatPNG, 400, 400)[:80]), 100, 100}); !errors.Is(pic.err, errBroken) || pic.tex != nil {
		t.Errorf("a cut file: %v", pic.err)
	}
	runtime.GC()
}

// A named pipe must not hold a worker up.
func TestReadHeaderOfAPipe(t *testing.T) {
	p := write(t, "x", nil) + ".pipe"
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(p)
	if _, err := readHeader(p); !errors.Is(err, errUnreadable) {
		t.Errorf("a pipe: %v", err)
	}
}
