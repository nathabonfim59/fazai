//go:build linux

package stage

import (
	"slices"
	"sync"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

const (
	// cacheBudget bounds the pixels kept for images on screen and their neighbors: five full
	// screens at 4K.
	cacheBudget = 160 << 20
	loadWorkers = 2
	// bigImage is where decodes start to take turns, so two huge files never add up.
	bigImage = 16_000_000
)

// imageKey is one image scaled for one box, in physical pixels.
type imageKey struct {
	path string
	w, h int
}

func (k imageKey) bytes() int { return k.w * k.h * 4 }

// picture is a decoded image, or why there is none.
type picture struct {
	tex   *gdk.Texture // nil when err is set
	w, h  int          // the texture's size
	ratio float64      // width over height of the image
	small bool         // enlarged as far as it may be: shown at the texture's size, not stretched
	err   error
	stamp stamp
}

func (p *picture) bytes() int { return p.w * p.h * 4 }

// release drops the pixels at once: the collector does not see how large they are. A widget
// still showing the texture keeps its own reference.
func (p *picture) release() {
	if p.tex != nil {
		coreglib.Destroy(p.tex)
		p.tex = nil
	}
}

type cached struct {
	pic *picture
	gen int // the refresh this was last compared with its file for
}

// loader decodes images on its workers and keeps the wanted ones. Its owners say what they want,
// most urgent first, each time that changes; whatever is no longer wanted is never started and
// is the first to be dropped. Everything but the workers runs on the GTK main thread, and the
// textures are only touched and released there.
type loader struct {
	post   func(func()) bool
	decode func(imageKey) *picture
	stat   func(string) (stamp, error)
	ready  func(imageKey) // an image arrived, failed or changed
	budget int

	mu     sync.Mutex
	wake   *sync.Cond
	wants  map[any][]imageKey
	owners []any // the latest first
	order  []imageKey
	cache  map[imageKey]*cached
	busy   map[imageKey]bool
	gen    int
	closed bool
	wg     sync.WaitGroup
}

func newLoader(post func(func()) bool, ready func(imageKey)) *loader {
	l := &loader{
		post: post, decode: decodeImage, stat: statImage, ready: ready, budget: cacheBudget,
		wants: make(map[any][]imageKey), cache: make(map[imageKey]*cached), busy: make(map[imageKey]bool),
	}
	l.wake = sync.NewCond(&l.mu)
	return l
}

func (l *loader) start() {
	for range loadWorkers {
		l.wg.Add(1)
		go l.work()
	}
}

// get is the picture for k, or nil while there is none yet.
func (l *loader) get(k imageKey) *picture {
	l.mu.Lock()
	defer l.mu.Unlock()
	if c := l.cache[k]; c != nil {
		return c.pic
	}
	return nil
}

// want replaces what owner needs, most urgent first. An empty list forgets the owner.
func (l *loader) want(owner any, keys []imageKey) {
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
	seen := make(map[imageKey]bool)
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

// refresh has the wanted images compared with their files again: a plugin that shows a view once
// more may have written them anew.
func (l *loader) refresh() {
	l.mu.Lock()
	l.gen++
	l.wake.Broadcast()
	l.mu.Unlock()
}

// trimLocked drops what is over the budget, least wanted first. An unwanted image goes even
// under it when nothing is wanted at all, so a closed view leaves nothing behind.
func (l *loader) trimLocked() {
	rank := make(map[imageKey]int, len(l.order))
	for i, k := range l.order {
		rank[k] = i
	}
	drop := func(k imageKey) {
		l.cache[k].pic.release()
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
		worst, at := imageKey{}, -1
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
type job struct {
	key imageKey
	old *picture // set when only a changed file needs decoding again
	gen int
}

// nextLocked picks the most urgent missing image that fits the budget beside the more urgent
// ones, then the most urgent one not yet compared with its file.
func (l *loader) nextLocked() (job, bool) {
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
			return job{key: k, gen: l.gen}, true
		}
	}
	for _, k := range l.order {
		if c := l.cache[k]; c != nil && c.gen != l.gen && !l.busy[k] {
			return job{key: k, old: c.pic, gen: l.gen}, true
		}
	}
	return job{}, false
}

func (l *loader) work() {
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
		var old stamp
		if j.old != nil {
			old = j.old.stamp
		}
		l.mu.Unlock()

		var pic *picture
		if j.old != nil {
			if s, err := l.stat(j.key.path); err != nil || s != old {
				pic = l.decode(j.key)
			}
		} else {
			pic = l.decode(j.key)
		}
		if !l.post(func() { l.finish(j, pic) }) {
			// Shutting down: the main loop won't run it, and nothing else holds pic.
			if pic != nil {
				pic.release()
			}
			return
		}
	}
}

// finish stores a worker's result on the GTK main thread; a nil pic means the file is unchanged.
func (l *loader) finish(j job, pic *picture) {
	l.mu.Lock()
	delete(l.busy, j.key)
	if l.closed {
		l.mu.Unlock()
		if pic != nil {
			pic.release()
		}
		return
	}
	c := l.cache[j.key]
	if pic != nil {
		if c != nil {
			c.pic.release()
		}
		l.cache[j.key] = &cached{pic: pic, gen: j.gen}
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

// close stops the workers without waiting for a decode under way, and drops every image.
func (l *loader) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	for _, c := range l.cache {
		c.pic.release()
	}
	l.cache, l.wants, l.owners, l.order = nil, nil, nil, nil
	l.wake.Broadcast()
}
