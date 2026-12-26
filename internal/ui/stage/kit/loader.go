package kit

import (
	"slices"
	"sync"
)

const (
	// cacheBudget bounds the pixels kept for images on screen and their neighbors: five full
	// screens at 4K.
	cacheBudget = 160 << 20
	loadWorkers = 2
	// BigImage is where decodes start to take turns, so two huge files never add up.
	BigImage = 16_000_000
)

// ImageKey is one image scaled for one box, in physical pixels.
type ImageKey struct {
	Path string
	W, H int
}

func (k ImageKey) bytes() int { return k.W * k.H * 4 }

// Picture is a decoded image, or why there is none. T is what the UI draws it from.
type Picture[T comparable] struct {
	Tex   T       // the zero value when Err is set
	W, H  int     // the texture's size
	Ratio float64 // width over height of the image
	Small bool    // enlarged as far as it may be: shown at the texture's size, not stretched
	Err   error
	Stamp Stamp
}

func (p *Picture[T]) bytes() int { return p.W * p.H * 4 }

type cached[T comparable] struct {
	pic *Picture[T]
	gen int // the refresh this was last compared with its file for
}

// Loader decodes images on its workers and keeps the wanted ones. Its owners say what they want,
// most urgent first, each time that changes; whatever is no longer wanted is never started and
// is the first to be dropped. Everything but the workers runs on the UI thread, and the textures
// are only touched and released there.
type Loader[T comparable] struct {
	post   func(func()) bool
	decode func(ImageKey) *Picture[T]
	free   func(T) // nil when the collector does it
	stat   func(string) (Stamp, error)
	ready  func(ImageKey) // an image arrived, failed or changed
	budget int

	mu     sync.Mutex
	wake   *sync.Cond
	wants  map[any][]ImageKey
	owners []any // the latest first
	order  []ImageKey
	cache  map[ImageKey]*cached[T]
	busy   map[ImageKey]bool
	gen    int
	closed bool
	wg     sync.WaitGroup
}

// NewLoader makes a loader that is idle until Start. post runs a func on the UI thread, or reports
// false once it no longer will. decode runs on a worker.
func NewLoader[T comparable](post func(func()) bool, decode func(ImageKey) *Picture[T], free func(T), ready func(ImageKey)) *Loader[T] {
	l := &Loader[T]{
		post: post, decode: decode, free: free, stat: StatImage, ready: ready, budget: cacheBudget,
		wants: make(map[any][]ImageKey), cache: make(map[ImageKey]*cached[T]), busy: make(map[ImageKey]bool),
	}
	l.wake = sync.NewCond(&l.mu)
	return l
}

// release drops p's pixels at once: the collector may not see how large they are. Whatever still
// shows the texture keeps its own reference.
func (l *Loader[T]) release(p *Picture[T]) {
	var none T
	if p.Tex != none {
		if l.free != nil {
			l.free(p.Tex)
		}
		p.Tex = none
	}
}

// Start starts the workers.
func (l *Loader[T]) Start() {
	for range loadWorkers {
		l.wg.Add(1)
		go l.work()
	}
}

// Get is the picture for k, or nil while there is none yet.
func (l *Loader[T]) Get(k ImageKey) *Picture[T] {
	l.mu.Lock()
	defer l.mu.Unlock()
	if c := l.cache[k]; c != nil {
		return c.pic
	}
	return nil
}

// Want replaces what owner needs, most urgent first. An empty list forgets the owner.
func (l *Loader[T]) Want(owner any, keys []ImageKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || slices.Equal(keys, l.wants[owner]) {
		return
	}
	if len(keys) == 0 {
		delete(l.wants, owner)
		l.owners = slices.DeleteFunc(l.owners, func(o any) bool { return o == owner })
	} else {
		if l.wants[owner] == nil {
			l.owners = slices.Insert(l.owners, 0, owner)
		}
		l.wants[owner] = slices.Clone(keys)
	}
	l.order = l.order[:0]
	seen := make(map[ImageKey]bool)
	for _, o := range l.owners {
		for _, k := range l.wants[o] {
			if !seen[k] {
				seen[k] = true
				l.order = append(l.order, k)
			}
		}
	}
	l.trimLocked()
	l.wake.Broadcast()
}

// Refresh has the wanted images compared with their files again: a plugin that shows a view once
// more may have written them anew.
func (l *Loader[T]) Refresh() {
	l.mu.Lock()
	l.gen++
	l.wake.Broadcast()
	l.mu.Unlock()
}

// trimLocked drops what is over the budget, least wanted first. An unwanted image goes even
// under it when nothing is wanted at all, so a closed view leaves nothing behind.
func (l *Loader[T]) trimLocked() {
	rank := make(map[ImageKey]int, len(l.order))
	for i, k := range l.order {
		rank[k] = i
	}
	drop := func(k ImageKey) {
		l.release(l.cache[k].pic)
		delete(l.cache, k)
	}
	total := 0
	for k, c := range l.cache {
		if _, ok := rank[k]; !ok && len(l.order) == 0 {
			drop(k)
			continue
		}
		total += c.pic.bytes()
	}
	for total > l.budget {
		worst, at := ImageKey{}, -1
		for k := range l.cache {
			r, ok := rank[k]
			if !ok {
				r = len(l.order)
			}
			if r > at && l.cache[k].pic.bytes() > 0 {
				worst, at = k, r
			}
		}
		if at <= 0 {
			return // the one on screen stays, however large
		}
		total -= l.cache[worst].pic.bytes()
		drop(worst)
	}
}

// job is what a worker does next.
type job[T comparable] struct {
	key ImageKey
	old *Picture[T] // set when only a changed file needs decoding again
	gen int
}

// nextLocked picks the most urgent missing image that fits the budget beside the more urgent
// ones, then the most urgent one not yet compared with its file.
func (l *Loader[T]) nextLocked() (job[T], bool) {
	used := 0
	for i, k := range l.order {
		c := l.cache[k]
		if c != nil {
			used += c.pic.bytes()
			continue
		}
		used += k.bytes()
		if i > 0 && used > l.budget {
			break
		}
		if !l.busy[k] {
			return job[T]{key: k, gen: l.gen}, true
		}
	}
	for _, k := range l.order {
		if c := l.cache[k]; c != nil && c.gen != l.gen && !l.busy[k] {
			return job[T]{key: k, old: c.pic, gen: l.gen}, true
		}
	}
	return job[T]{}, false
}

func (l *Loader[T]) work() {
	defer l.wg.Done()
	for {
		l.mu.Lock()
		j, ok := l.nextLocked()
		for !ok && !l.closed {
			l.wake.Wait()
			j, ok = l.nextLocked()
		}
		if l.closed {
			l.mu.Unlock()
			return
		}
		l.busy[j.key] = true
		var old Stamp
		if j.old != nil {
			old = j.old.Stamp
		}
		l.mu.Unlock()

		var pic *Picture[T]
		if j.old != nil {
			if s, err := l.stat(j.key.Path); err != nil || s != old {
				pic = l.decode(j.key)
			}
		} else {
			pic = l.decode(j.key)
		}
		if !l.post(func() { l.finish(j, pic) }) {
			// Shutting down: the main loop won't run it, and nothing else holds pic.
			if pic != nil {
				l.release(pic)
			}
			return
		}
	}
}

// finish stores a worker's result on the UI thread; a nil pic means the file is unchanged.
func (l *Loader[T]) finish(j job[T], pic *Picture[T]) {
	l.mu.Lock()
	delete(l.busy, j.key)
	if l.closed {
		l.mu.Unlock()
		if pic != nil {
			l.release(pic)
		}
		return
	}
	c := l.cache[j.key]
	if pic != nil {
		if c != nil {
			l.release(c.pic)
		}
		l.cache[j.key] = &cached[T]{pic: pic, gen: j.gen}
		l.trimLocked()
	} else if c != nil {
		c.gen = j.gen
	}
	l.wake.Broadcast()
	l.mu.Unlock()
	if pic != nil {
		l.ready(j.key)
	}
}

// Close stops the workers without waiting for a decode under way, and drops every image.
func (l *Loader[T]) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	for _, c := range l.cache {
		l.release(c.pic)
	}
	l.cache, l.wants, l.owners, l.order = nil, nil, nil, nil
	l.wake.Broadcast()
}
