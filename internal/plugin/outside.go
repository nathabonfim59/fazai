package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// Changes to plugins.json that fazai didn't make. Any program of the user's can write there, a
// command of the agent's too, so what the user agreed to is also kept apart, in agreedFile. What
// plugins.json gives beyond that doesn't count until the user agrees; what it takes away does.
// This catches an edit, not a program that rewrites both files.

const (
	agreedFile  = "agreed.json"
	runningFile = ".running" // locked while a daemon uses the folder
)

var errRunning = errors.New("fazai is running, but this command can't reach it, so nothing was changed; run it again without FAZAI_SOCKET, or quit fazai first")

// read is plugins.json, or its copy, as it is; nil when there is none.
func (d disk) read(name string) (*diskState, error) {
	data, err := d.dir.Read(name, maxStateSize)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil // emptied is as good as gone
	}
	return d.parse(name, data)
}

// bare is what of found is sure without a copy: what it takes away.
func bare(found *diskState) *diskState {
	st := &diskState{Version: found.Version, BuiltInOff: found.BuiltInOff, FoldersOff: found.FoldersOff, Plugins: map[string]*diskEntry{}}
	for id, vals := range found.Settings {
		for key, raw := range vals {
			if len(givenPaths(raw)) > 0 {
				// Not nil: that is the plugin's default, which can be longer than the user's list.
				raw = json.RawMessage("[]")
			}
			st.setValue(id, key, raw)
		}
	}
	return st
}

// sure is what still counts when plugins.json can't be read: what the user switched off stays off.
func (d disk) sure() *diskState {
	st := &diskState{Version: stateVersion, Plugins: map[string]*diskEntry{}}
	if agreed, err := d.read(agreedFile); err == nil && agreed != nil {
		st, _ = guard(st, agreed)
	}
	return st
}

// held is plugins.json as the user agreed to it, and what waits for their answer.
type held struct {
	st, found *diskState
	more      []string // the plugins found gives more than agreed to
	never     []string // those of them that no copy says anything about
}

// marked is st for the copy, with why the plugins in more still wait.
func (st *diskState) marked(h held, more []string) *diskState {
	c := *st
	c.NeverKept = slices.DeleteFunc(slices.Clone(h.never), func(id string) bool { return !slices.Contains(more, id) })
	return &c
}

// keep is st, which was changed from h.st, for plugins.json: with what still waits for an answer.
func (h held) keep(st *diskState, decided, done []string) *diskState {
	out := *st
	out.NeverKept = nil
	out.Plugins, out.Folders = maps.Clone(st.Plugins), maps.Clone(st.Folders)
	out.FoldersOff, out.Settings = maps.Clone(st.FoldersOff), maps.Clone(st.Settings)
	out.Places = maps.Clone(st.Places)
	for _, id := range h.more {
		if slices.Contains(done, id) {
			continue
		}
		if !slices.Contains(decided, id) {
			if e := h.found.Plugins[id]; e != nil {
				out.Plugins[id] = e
			}
			if out.BuiltInOff = without(out.BuiltInOff, id); slices.Contains(h.found.BuiltInOff, id) {
				out.BuiltInOff = append(out.BuiltInOff, id)
			}
			put(&out.Places, id, reapply(h.found.Places[id], h.st.Places[id], st.Places[id], func(a, b agreedPlace) bool { return samePath(a.Path, b.Path) }))
		}
		put(&out.Folders, id, reapply(h.found.Folders[id], h.st.Folders[id], st.Folders[id], func(a, b userFolder) bool { return samePath(a.Path, b.Path) }))
		put(&out.FoldersOff, id, reapply(h.found.FoldersOff[id], h.st.FoldersOff[id], st.FoldersOff[id], samePath))
		vals := maps.Clone(h.found.Settings[id])
		if vals == nil {
			vals = map[string]json.RawMessage{}
		}
		for key, raw := range st.Settings[id] {
			if !bytes.Equal(raw, h.st.Settings[id][key]) {
				vals[key] = raw
			}
		}
		for key := range h.st.Settings[id] {
			if _, there := st.Settings[id][key]; !there {
				delete(vals, key)
			}
		}
		if out.Settings == nil {
			out.Settings = map[string]map[string]json.RawMessage{}
		}
		if out.Settings[id] = vals; len(vals) == 0 {
			delete(out.Settings, id)
		}
	}
	return &out
}

func put[T any](m *map[string][]T, id string, list []T) {
	if *m == nil {
		*m = map[string][]T{}
	}
	if (*m)[id] = list; len(list) == 0 {
		delete(*m, id)
	}
}

// reapply makes the change from before to after in list too.
func reapply[T comparable](list, before, after []T, same func(a, b T) bool) []T {
	out := slices.Clone(list)
	drop := func(v T) { out = slices.DeleteFunc(out, func(o T) bool { return same(o, v) }) }
	for _, v := range before {
		if !slices.ContainsFunc(after, func(o T) bool { return same(o, v) }) {
			drop(v)
		}
	}
	for _, v := range after {
		if !slices.Contains(before, v) {
			drop(v)
			out = append(out, v)
		}
	}
	return out
}

// view is all st says about one plugin, for comparing.
func (st *diskState) view(id string) string { return st.shown(id, st.Places[id]) }

// without is view without where the folders lead.
func (st *diskState) without(id string) string { return st.shown(id, nil) }

func (st *diskState) shown(id string, places []agreedPlace) string {
	c := st.choices(id)
	data, err := json.Marshal([]any{append([]agreedPlace{}, places...), st.Plugins[id], slices.Contains(st.BuiltInOff, id),
		append([]userFolder{}, c.folders...), append([]string{}, c.off...), len(c.settings), c.settings})
	if err != nil {
		return ""
	}
	return string(data)
}

// open are the plugins in ids that still wait for the answer to what h says about them.
func (h held) open(now held, ids []string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		return !slices.Contains(now.more, id) || now.found.view(id) != h.found.view(id)
	})
}

// guard returns found without what it adds to agreed, and the plugins that would have got more.
func guard(found, agreed *diskState) (*diskState, []string) {
	st := *found
	st.Plugins, st.Folders = maps.Clone(found.Plugins), maps.Clone(found.Folders)
	st.FoldersOff, st.Settings = maps.Clone(found.FoldersOff), maps.Clone(found.Settings)
	st.Places = maps.Clone(agreed.Places) // always: only a yes knows them
	more := map[string]bool{}

	for _, id := range agreed.BuiltInOff {
		if !slices.Contains(st.BuiltInOff, id) {
			st.BuiltInOff = append(slices.Clone(st.BuiltInOff), id)
			more[id] = true
		}
	}
	for id, e := range found.Plugins {
		was := agreed.Plugins[id]
		if !e.Enabled || was != nil && was.Enabled && was.Hash == e.Hash && was.Link == e.Link && covered(was.Granted, e.Granted) {
			continue
		}
		more[id] = true
		if was == nil {
			was = &diskEntry{Link: e.Link}
		}
		st.Plugins[id] = was
	}
	for id, list := range found.Folders {
		kept := slices.DeleteFunc(slices.Clone(list), func(f userFolder) bool {
			return !slices.ContainsFunc(agreed.Folders[id], func(o userFolder) bool {
				return o.Path == f.Path && o.Real == f.Real && o.ID == f.ID && (o.Write || !f.Write)
			})
		})
		if len(kept) < len(list) {
			more[id] = true
			st.Folders[id] = kept
		}
	}
	// What was switched off for a plugin that is gone stays so, but there is nothing to ask.
	gone := func(id string) bool { return agreed.Plugins[id] != nil && found.Plugins[id] == nil }
	for id, list := range agreed.FoldersOff {
		for _, o := range list {
			if !slices.ContainsFunc(st.FoldersOff[id], func(p string) bool { return samePath(o, p) }) {
				more[id] = more[id] || !gone(id)
				st.switchFolder(id, o, true)
			}
		}
	}
	for id, list := range found.Places {
		if slices.ContainsFunc(list, func(p agreedPlace) bool { return !slices.Contains(agreed.Places[id], p) }) {
			more[id] = more[id] || !gone(id)
		}
	}
	keep := func(id, key string, raw json.RawMessage) {
		more[id] = more[id] || !gone(id)
		st.setValue(id, key, raw)
	}
	for id, vals := range found.Settings {
		for key, raw := range vals {
			had := givenPaths(agreed.Settings[id][key])
			if slices.ContainsFunc(givenPaths(raw), func(e pathEntry) bool { return !slices.Contains(had, e) }) {
				keep(id, key, agreed.Settings[id][key])
			}
		}
	}
	for id, vals := range agreed.Settings {
		for key, raw := range vals {
			// Without the user's list the plugin's own default counts, which can be longer.
			var list []pathEntry
			if _, there := found.Settings[id][key]; !there && json.Unmarshal(raw, &list) == nil {
				keep(id, key, raw)
			}
		}
	}
	maps.DeleteFunc(more, func(_ string, ask bool) bool { return !ask })
	return &st, slices.Sorted(maps.Keys(more))
}

// givenPaths are the entries of a list of paths that give access.
func givenPaths(raw json.RawMessage) []pathEntry {
	var list []pathEntry
	if json.Unmarshal(raw, &list) != nil {
		return nil // a setting of another type
	}
	return slices.DeleteFunc(list, func(e pathEntry) bool { return !wider(e.Access, core.PathNone) })
}

// begin makes the copy what is in effect, and keeps where the folders of the plugins that come with
// fazai lead, the first time each is there: those plugins are on without a question. One that leads
// somewhere else than its name says waits for a yes, in plugins.json: a link could be there before
// fazai first ran, or since the copy was deleted. Call it with the plugin folder locked.
func (m *Manager) begin() error {
	lookAgain()
	h, err := m.disk.compare()
	if err != nil {
		return err
	}
	st := *h.st
	var ask []func(*diskState)
	added := false
	for _, id := range m.builtInIDs() {
		r := m.readBuiltIn(id, h.st)
		if r.b == nil || !r.enabled {
			continue
		}
		now, err := m.placesNow(r.b.manifest, r.you)
		if err != nil {
			m.log.Warn("a plugin that comes with fazai doesn't get all of its folders", "plugin", id, "err", err)
		}
		for _, p := range now {
			switch {
			case r.you.place(p.Path).Real != "":
			case leads(m.opt.Home, p.Path, p.Real) == "":
				st.setPlace(id, p)
				added = true
			default:
				ask = append(ask, func(file *diskState) { file.setPlace(id, p) })
			}
		}
	}
	file := h.keep(&st, nil, nil)
	for _, add := range ask {
		add(file)
	}
	_, more := guard(file, &st)
	if err := m.disk.write(agreedFile, st.marked(h, more)); err != nil || !added && len(ask) == 0 {
		return err
	}
	return m.disk.write(stateFile, file)
}

// occupy marks the folder as used by a running fazai, until the file is closed.
func (d disk) occupy() (*os.File, error) {
	f, err := d.open(runningFile)
	if err != nil {
		return nil, err
	}
	for range 20 { // a command line may be looking at it right now
		if ok, err := tryLock(f); ok || err != nil {
			return f, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.Close()
	return nil, errors.New("another fazai uses the plugin folder")
}

// free refuses while a daemon uses the folder: changes then go through it, where they are asked
// about when a command makes them.
func (d disk) free() error {
	f, err := d.open(runningFile)
	if err != nil {
		return err
	}
	defer f.Close()
	for range 10 { // another command line may be looking at it right now
		ok, err := tryLock(f)
		if err != nil {
			return err
		}
		if ok {
			unlock(f)
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errRunning
}

// Outside is a change to plugins.json that fazai didn't make and that gives plugins more.
type Outside struct {
	tools.Change
	Drop func() error // the user said no: plugins.json goes back to what they agreed to
}

// noteOutside passes what waits for the user's answer on, once.
func (m *Manager) noteOutside(h held) {
	m.mu.Lock()
	known := m.outside != nil && len(m.outside.open(h, h.more)) == len(h.more)
	if !known {
		m.outside = &h
	}
	m.mu.Unlock()
	if known {
		return
	}
	m.log.Warn("plugins.json gives more than fazai knows the user agreed to; that doesn't count", "no copy", len(h.never) > 0, "plugins", strings.Join(h.more, ", "))
	if m.opt.Outside == nil {
		return
	}
	title, text, asked := m.outsideText(h)
	go m.opt.Outside(Outside{
		Change: tools.Change{Title: title, Detail: text,
			Run: func(context.Context) error { return m.adopt(h, asked) }},
		Drop: func() error {
			return m.disk.locked(m.ctx, func() error {
				now, err := m.disk.compare()
				if err != nil {
					return err
				}
				m.forgetOutside()
				ids := h.open(now, h.more)
				for _, id := range ids {
					for _, p := range now.unplaced(id) {
						if m.isBuiltIn(id) { // else it would be asked again at every start
							now.st.switchFolder(id, p.Path, true)
						}
					}
				}
				return m.disk.settle(now.st, nil, ids)
			})
		},
	})
}

// forgetOutside makes the same change count as a new one when it comes again.
func (m *Manager) forgetOutside() {
	m.mu.Lock()
	m.outside = nil
	m.mu.Unlock()
}

// manifestIn is the plugin.json of id as st has it, nil when it can't be read, and whether it is on.
func (m *Manager) manifestIn(st *diskState, id string) (mf *Manifest, on bool) {
	on = !slices.Contains(st.BuiltInOff, id)
	if e := st.Plugins[id]; e != nil {
		on = e.Enabled
		if src, err := m.disk.source(id, e); err == nil {
			mf = src.manifest
		}
	} else if r := m.readBuiltIn(id, st); r.b != nil {
		mf = r.b.manifest
	}
	return mf, on
}

// linked reports whether a plugin that comes with fazai waits only because its folders lead
// somewhere else than their names say: see begin.
func (m *Manager) linked(h held, id string) bool {
	return m.isBuiltIn(id) && len(h.unplaced(id)) > 0 && h.found.without(id) == h.st.without(id) &&
		!slices.ContainsFunc(h.found.Places[id], func(p agreedPlace) bool {
			return !slices.Contains(h.st.Places[id], p) && !slices.Contains(h.unplaced(id), p)
		})
}

// unplaced are the places in plugins.json for folders the user hasn't agreed to a place for.
func (h held) unplaced(id string) []agreedPlace {
	you := h.st.choices(id)
	return slices.DeleteFunc(slices.Clone(h.found.Places[id]), func(p agreedPlace) bool { return you.place(p.Path).Real != "" })
}

// outsideText is the question, and where the folders in it lead.
func (m *Manager) outsideText(h held) (title, text string, at map[string][]agreedPlace) {
	places, found, after := map[string][]agreedPlace{}, h.found, ""
	linked, never := true, true
	for _, id := range h.more {
		is := m.linked(h, id)
		linked = linked && is
		never = never && (is || slices.Contains(h.never, id))
	}
	var b strings.Builder
	switch {
	case linked:
		title = "Using folders that lead somewhere else"
		b.WriteString("Folders of plugins that come with fazai lead somewhere else than their names say:")
		after = "\nUse them there? If you didn't make them lead there, say no: then those folders are switched off."
	case never:
		title = "Keeping your plugins"
		b.WriteString("fazai now keeps its own copy of what you agreed to for your plugins, and has none yet. In plugins.json you had chosen this:")
		after = "\nKeep it? If you didn't choose it, say no: then none of it counts."
	default:
		title = "Taking over a change to your plugins"
		b.WriteString("The file plugins.json was changed or deleted, and not by fazai. If that wasn't you, say no. It would give this:")
	}
	for _, id := range h.more {
		mf, on := m.manifestIn(found, id)
		state := "off"
		if on {
			state = "on"
		}
		if mf == nil {
			fmt.Fprintf(&b, "\nThe plugin with the id %s, %s. Its files can't be read.", clip(id, 40), state)
			continue
		}
		you, err := m.asking(mf, found.choices(id))
		places[id] = you.places
		fmt.Fprintf(&b, "\n“%s”, id %s, %s.\n%s", mf.Name, id, state, mayText(mf, m.opt.Home, you))
		if err != nil {
			fmt.Fprintf(&b, "\nNever this: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
		}
	}
	b.WriteString(after)
	return title, b.String(), places
}

// adopt takes over what h found, after a yes. What changed since isn't what the user said yes to.
// asked is where the folders in the question led.
func (m *Manager) adopt(h held, asked map[string][]agreedPlace) error {
	found, ids := h.found, h.more
	m.opMu.Lock()
	defer m.opMu.Unlock()
	err := m.disk.locked(m.ctx, func() error {
		now, err := m.disk.compare()
		if err != nil {
			return err
		}
		if ids = h.open(now, ids); len(ids) == 0 {
			m.forgetOutside()
			_, _ = m.disk.load() // asks about what there is now
			return errors.New("the plugins were changed meanwhile")
		}
		st := now.st
		for _, id := range ids {
			if m.isBuiltIn(id) {
				if st.BuiltInOff = without(st.BuiltInOff, id); slices.Contains(found.BuiltInOff, id) {
					st.BuiltInOff = append(st.BuiltInOff, id)
				}
			} else if e := found.Plugins[id]; e != nil {
				st.Plugins[id] = e
			}
			st.forget(id)
			you := found.choices(id)
			if mf, _ := m.manifestIn(found, id); mf != nil {
				lookAgain()
				now, _ := m.placesNow(mf, you) // what is refused gets no place, and so no access
				if !samePlaces(now, asked[id]) {
					m.forgetOutside()
					_, _ = m.disk.load() // asks about what there is now
					return errPlacesChanged
				}
				st.setPlaces(id, now)
			}
			for _, f := range you.folders {
				if err := st.addFolder(id, f); err != nil {
					return err
				}
			}
			for _, o := range you.off {
				st.switchFolder(id, o, true)
			}
			for k, raw := range you.settings {
				st.setValue(id, k, raw)
			}
		}
		m.forgetOutside()
		return m.disk.settle(st, nil, ids)
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.refresh(id, "its files or settings"); err != nil {
			return err
		}
	}
	return nil
}
