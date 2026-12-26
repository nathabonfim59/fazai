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

// pending refuses to save over what the user wasn't asked about yet. The daemon asks, and keeps it
// until the answer; the command line would lose it.
func (d disk) pending() error {
	if d.daemon.Load() {
		return nil
	}
	if _, _, more, _, err := d.compare(); err != nil || len(more) == 0 {
		return err
	}
	return errors.New("plugins.json gives plugins something fazai has to ask you about first; start fazai, answer it, and try again")
}

// guard returns found without what it adds to agreed, and the plugins that would have got more.
func guard(found, agreed *diskState) (*diskState, []string) {
	st := *found
	st.Plugins, st.Folders = maps.Clone(found.Plugins), maps.Clone(found.Folders)
	st.FoldersOff, st.Settings = maps.Clone(found.FoldersOff), maps.Clone(found.Settings)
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
				return o.Path == f.Path && o.Real == f.Real && (o.Write || !f.Write)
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

// settle makes the copy what is in effect. Call it with the lock held. Without a copy none is made
// before the user answered, so that the question stays the same at the next start.
func (d disk) settle() error {
	st, err := d.load()
	if err != nil {
		return err
	}
	if _, _, more, fresh, err := d.compare(); err != nil || fresh && len(more) > 0 {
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
	ok, err := tryLock(f)
	if err != nil {
		return err
	}
	if !ok {
		return errRunning
	}
	unlock(f)
	return nil
}

// Outside is a change to plugins.json that fazai didn't make and that gives plugins more.
type Outside struct {
	tools.Change
	Drop func() error // the user said no: plugins.json goes back to what they agreed to
}

// noteOutside passes a change found in plugins.json on, once. fresh is without a copy to compare with.
func (m *Manager) noteOutside(found *diskState, ids []string, fresh bool) {
	m.mu.Lock()
	known := m.outside != nil && reflect.DeepEqual(m.outside, found)
	m.outside = found
	m.mu.Unlock()
	if known {
		return
	}
	title := "Taking over a change to your plugins"
	if fresh {
		title = "Keeping your plugins"
	}
	m.log.Warn("plugins.json gives more than fazai knows the user agreed to; that doesn't count", "no copy", fresh, "plugins", strings.Join(ids, ", "))
	if m.opt.Outside == nil {
		return
	}
	go m.opt.Outside(Outside{
		Change: tools.Change{Title: title, Detail: m.outsideText(found, ids, fresh),
			Run: func(context.Context) error { return m.adopt(found, ids) }},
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

func (m *Manager) outsideText(found *diskState, ids []string, fresh bool) string {
	var b strings.Builder
	if fresh {
		b.WriteString("fazai now keeps its own copy of what you agreed to for your plugins, and has none yet. In plugins.json you had chosen this:")
	} else {
		b.WriteString("The file plugins.json was changed or deleted, and not by fazai. If that wasn't you, say no. It would give this:")
	}
	for _, id := range ids {
		var mf *Manifest
		on := !slices.Contains(found.BuiltInOff, id)
		if e := found.Plugins[id]; e != nil {
			on = e.Enabled
			if src, err := m.disk.source(id, e); err == nil {
				mf = src.manifest
			}
		} else if r := m.readBuiltIn(id, found); r.b != nil {
			mf = r.b.manifest
		}
		state := "off"
		if on {
			state = "on"
		}
		if mf == nil {
			fmt.Fprintf(&b, "\nThe plugin with the id %s, %s. Its files can't be read.", clip(id, 40), state)
			continue
		}
		fmt.Fprintf(&b, "\n“%s”, id %s, %s.\n%s", mf.Name, id, state, mayText(mf, m.opt.Home, found.choices(id)))
	}
	if fresh {
		b.WriteString("\nKeep it? If you didn't choose it, say no: then none of it counts.")
	}
	return b.String()
}

// adopt takes over what found says about these plugins, after a yes.
func (m *Manager) adopt(found *diskState, ids []string) error {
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
