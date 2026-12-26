package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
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
	return d.parse(name, data)
}

// guard returns found without what it adds to agreed, and the plugins that would have got more.
func guard(found, agreed *diskState) (*diskState, []string) {
	st := *found
	st.Plugins, st.Folders = maps.Clone(found.Plugins), maps.Clone(found.Folders)
	st.FoldersOff, st.Settings = maps.Clone(found.FoldersOff), maps.Clone(found.Settings)
	st.Places = agreed.Places // always: only a yes knows them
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
	for id, list := range agreed.FoldersOff {
		for _, o := range list {
			if !slices.ContainsFunc(st.FoldersOff[id], func(p string) bool { return samePath(o, p) }) {
				more[id] = true
				st.switchFolder(id, o, true)
			}
		}
	}
	for id, list := range found.Places {
		if slices.ContainsFunc(list, func(p agreedPlace) bool { return !slices.Contains(agreed.Places[id], p) }) {
			more[id] = true
		}
	}
	keep := func(id, key string, raw json.RawMessage) {
		more[id] = true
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

// settle makes the copy what is in effect. Call it with the lock held.
func (d disk) settle() error {
	st, err := d.load()
	if err != nil {
		return err
	}
	return d.write(agreedFile, st)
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

// noteOutside passes a change found in plugins.json on, once.
func (m *Manager) noteOutside(found *diskState, ids []string) {
	m.mu.Lock()
	known := m.outside != nil && reflect.DeepEqual(m.outside, found)
	m.outside = found
	m.mu.Unlock()
	if known {
		return
	}
	m.log.Warn("plugins.json was changed by something else than fazai; what it adds doesn't count", "plugins", strings.Join(ids, ", "))
	if m.opt.Outside == nil {
		return
	}
	text, asked := m.outsideText(found, ids)
	go m.opt.Outside(Outside{
		Change: tools.Change{Title: "Taking over a change to your plugins", Detail: text,
			Run: func(context.Context) error { return m.adopt(found, ids, asked) }},
		Drop: func() error {
			return m.disk.locked(m.ctx, func() error {
				st, err := m.disk.load()
				if err != nil {
					return err
				}
				m.forgetOutside()
				return m.disk.save(st)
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

// outsideText is the question, and where the folders in it lead.
func (m *Manager) outsideText(found *diskState, ids []string) (string, map[string][]agreedPlace) {
	places := map[string][]agreedPlace{}
	var b strings.Builder
	b.WriteString("The file plugins.json was changed, and not by fazai. If that wasn't you, say no. It would give this:")
	for _, id := range ids {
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
	return b.String(), places
}

// adopt takes over what found says about these plugins, after a yes. asked is where their folders led
// then.
func (m *Manager) adopt(found *diskState, ids []string, asked map[string][]agreedPlace) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	err := m.disk.locked(m.ctx, func() error {
		st, err := m.disk.load()
		if err != nil {
			return err
		}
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
		return m.disk.save(st)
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
