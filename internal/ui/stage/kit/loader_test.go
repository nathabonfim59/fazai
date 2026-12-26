package kit

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// loadRig runs a loader with fake decodes and a main loop the test pumps.
type loadRig struct {
	*Loader[*int]
	t     *testing.T
	calls chan func()

	mu      sync.Mutex
	decoded []string
	stamps  map[string]Stamp
	arrived []string
}

func newLoadRig(t *testing.T) *loadRig {
	r := &loadRig{t: t, calls: make(chan func(), 100), stamps: make(map[string]Stamp)}
	r.Loader = NewLoader[*int](func(fn func()) bool { r.calls <- fn; return true }, nil, nil, func(k ImageKey) { r.arrived = append(r.arrived, k.Path) })
	r.decode = func(k ImageKey) *Picture[*int] {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.decoded = append(r.decoded, k.Path)
		return &Picture[*int]{W: k.W, H: k.H, Stamp: r.stamps[k.Path]}
	}
	r.stat = func(p string) (Stamp, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.stamps[p], nil
	}
	t.Cleanup(func() { r.Close(); r.wg.Wait() })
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

func keys(names ...string) []ImageKey {
	var out []ImageKey
	for _, n := range names {
		out = append(out, ImageKey{n, 10, 10})
	}
	return out
}

func TestLoaderReadsWhatIsWantedOnce(t *testing.T) {
	r := newLoadRig(t)
	r.Start()
	r.Want("view", keys("a", "b"))
	r.pump()
	r.Want("view", keys("b", "c", "a"))
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("decoded %v, want each once", got)
	}
	for _, k := range keys("a", "b", "c") {
		if r.Get(k) == nil {
			t.Errorf("%s isn't there", k.Path)
		}
	}
	r.Want("view", nil)
	if r.Get(keys("a")[0]) != nil {
		t.Error("a closed view left an image behind")
	}
}

func TestLoaderKeepsToItsBudget(t *testing.T) {
	r := newLoadRig(t)
	r.budget = 2 * 400
	r.Start()
	r.Want("view", keys("a", "b", "c", "d"))
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("decoded %v, want only what fits", got)
	}
	r.Want("view", keys("d", "c"))
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"c", "d"}) {
		t.Errorf("decoded %v after moving on", got)
	}
	if r.Get(keys("a")[0]) != nil || r.Get(keys("d")[0]) == nil {
		t.Error("the old images weren't the ones to go")
	}
	// One larger than everything allowed is still shown.
	big := ImageKey{"big", 1000, 1000}
	r.Want("view", []ImageKey{big})
	r.pump()
	if r.Get(big) == nil {
		t.Error("the image on screen was dropped for its size")
	}
}

func TestLoaderRefreshReadsChangedFilesOnly(t *testing.T) {
	r := newLoadRig(t)
	r.Start()
	r.Want("view", keys("a", "b"))
	r.pump()
	r.took()
	r.mu.Lock()
	r.stamps["b"] = Stamp{Size: 7}
	r.mu.Unlock()
	r.Refresh()
	r.pump()
	if got := r.took(); !slices.Equal(got, []string{"b"}) {
		t.Errorf("decoded %v again, want only the changed one", got)
	}
}

func TestLoaderCloseEndsTheWorkers(t *testing.T) {
	r := newLoadRig(t)
	r.Start()
	r.Want("view", keys("a"))
	r.pump()
	r.Close()
	done := make(chan struct{})
	go func() { r.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the workers are still there")
	}
	r.Want("view", keys("b")) // nothing happens
	r.pump()
}
