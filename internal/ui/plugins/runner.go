package plugins

import (
	"sync"

	"github.com/nathabonfim59/fazai/internal/core"
)

// runner is what the page does with the plugin host, apart from any toolkit. It is confined to
// the UI thread. Everything it asks of core.Plugins runs on a goroutine, one call at a time, and
// comes back through post.
type runner struct {
	plugins core.Plugins
	post    func(func()) bool
	shown   func() // brings the controls in line with the model

	work  sync.Mutex // held around calls into plugins
	queue []func()   // changes that wait for the one before them

	model   model
	reading bool
	acting  int // changes under way
	changes int // changes ever started: a list read before one is old news
	closed  bool
}

func (r *runner) refresh() {
	if r.closed || r.reading || r.acting > 0 {
		return
	}
	r.reading = true
	at := r.changes
	go func() {
		r.work.Lock()
		infos := r.plugins.List()
		r.work.Unlock()
		r.post(func() {
			r.reading = false
			if r.closed || at != r.changes {
				return
			}
			r.model.setInfos(infos)
			r.shown()
		})
	}()
}

// start runs do off the UI thread once every change before it has ended, and then done with what
// it left behind. In order, because of two values of one slider the last has to win.
func (r *runner) start(do func() result, done func(result)) {
	r.acting++
	r.changes++
	run := func() {
		go func() {
			r.work.Lock()
			res := do()
			r.work.Unlock()
			r.post(func() {
				r.acting--
				r.queue = r.queue[1:]
				if r.closed {
					return
				}
				if len(r.queue) > 0 {
					r.queue[0]()
				}
				done(res)
			})
		}()
	}
	r.queue = append(r.queue, run)
	if len(r.queue) == 1 {
		run()
	}
}

// alter changes a setting or folder when act says that there is something to change. The control
// shows the truth again either way.
func (r *runner) alter(id, opt string, act bool, do func(core.Plugins) error) {
	if r.closed {
		return
	}
	if act {
		r.start(func() result { return apply(r.plugins, do) }, func(res result) {
			r.model.settled(id, opt, res)
			r.shown()
		})
	}
	r.shown()
}

// change turns a plugin on or off, or removes it. again runs when it has to be asked once more.
func (r *runner) change(id string, q question, on bool, seen []string, again func()) {
	r.start(func() result { return change(r.plugins, id, q, on, seen) }, func(res result) {
		r.model.done(id, res)
		r.shown()
		if res.stale {
			again()
		}
	})
	r.shown()
}

// flipFolder switches a folder on or off, or takes away one the user added.
func (r *runner) flipFolder(id, line string, on bool) {
	e := r.model.find(id)
	if e == nil {
		return
	}
	for _, f := range e.info.Folders {
		if folderID(f) == line {
			r.alter(id, line, r.model.folder(id, f, on), func(c core.Plugins) error { return c.SetFolder(id, f.Path, on, f.Write) })
			return
		}
	}
}

func (r *runner) addFolders(id string, paths []string) {
	r.alter(id, addFolderID, r.model.addFolders(id, paths), func(c core.Plugins) error { return addFolders(c, id, paths) })
}

func (r *runner) editPaths(id, key string, c pathEdit) {
	r.alter(id, settingID(key), r.model.edit(id, key, c), func(h core.Plugins) error { return editPaths(h, id, key, c) })
}

func (r *runner) set(id, key string, value any) {
	r.alter(id, settingID(key), r.model.set(id, key, value), func(c core.Plugins) error { return c.SetSetting(id, key, value) })
}
