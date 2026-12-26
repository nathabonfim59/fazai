package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
)

// Info is a plugin with what the command line shows on top of core.PluginInfo.
type Info struct {
	core.PluginInfo
	Hash    string // of its files; Enable takes it to grant exactly what was shown
	Folder  string // "" for a plugin inside fazai
	Linked  bool   // used in place from Folder
	DataDir string
	Secrets []SecretInfo
}

// SecretInfo is a secret a plugin may use. The value is never shown.
type SecretInfo struct {
	Name string
	Set  bool
}

// Installed is what Install did.
type Installed struct {
	Info     Info
	Replaced string // the version that was there, "" when it is new
	// Kept is true when the plugin was on and stays on: the new version asks for nothing more.
	Kept bool
}

// List implements core.Plugins.
func (m *Manager) List() []core.PluginInfo {
	m.opMu.Lock()
	if !m.started {
		_ = m.scan() // logged there
	}
	m.opMu.Unlock()
	snap := m.snap.Load()
	out := make([]core.PluginInfo, len(snap.infos))
	for i, info := range snap.infos {
		out[i] = cloneInfo(info)
		markMissing(m.opt.Home, out[i].Settings) // the disk may be slow: not with m.mu
		m.showPlaces(&out[i])
	}
	return out
}

// showPlaces brings what the user sees of a plugin's folders up to date with the disk, and notes that
// they saw it: turning the plugin on then agrees to exactly that.
func (m *Manager) showPlaces(info *core.PluginInfo) {
	m.mu.Lock()
	r := m.records[info.ID]
	if r == nil || r.b == nil {
		m.mu.Unlock()
		return
	}
	mf, you, hash, builtIn := r.b.manifest, r.you, r.b.hash, r.builtIn
	ask := !r.enabled || r.agreed() != nil
	m.mu.Unlock()
	var asked *[]agreedPlace
	if ask {
		now, err := m.asking(mf, you)
		asked = &now.places
		info.Permissions = sentences(mf, m.opt.Home, now, true)
		if err != nil && info.Error == "" {
			info.Error = err.Error()
		}
	}
	a := accessOf(mf, m.opt.Home, you, false)
	for i := range info.Folders {
		f := &info.Folders[i]
		full, _ := expandHome(m.opt.Home, f.Path)
		if g := a.at(fromPermissions, full); f.On && !ask && !f.Added && g != nil && a.at(fromUser, full) == nil {
			// It gives nothing until it is switched on again. fazai looks at those of its own plugins when
			// it starts, which may not have been yet.
			f.On = g.real == "" && builtIn || g.moved(realPath(g.path)) == nil
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.records[info.ID] == r {
		r.listed, r.places = hash, asked
	}
}

// Info describes one plugin.
func (m *Manager) Info(id string) (Info, error) {
	for _, p := range m.List() {
		if p.ID == id {
			return m.details(p)
		}
	}
	return Info{}, fmt.Errorf("there is no plugin %q", clip(id, 40))
}

func (m *Manager) details(p core.PluginInfo) (Info, error) {
	out := Info{PluginInfo: p, DataDir: m.disk.data(p.ID)}
	r := m.current(p.ID)
	if r == nil {
		return out, nil
	}
	out.Linked = r.entry.Link != ""
	switch {
	case out.Linked:
		out.Folder = r.entry.Link
	case !r.builtIn:
		out.Folder = m.disk.installed(p.ID)
	}
	if r.b == nil {
		return out, nil
	}
	out.Hash = r.b.hash
	if names := r.b.manifest.Permissions.Secrets; len(names) > 0 {
		have, err := m.disk.secrets(p.ID)
		if err != nil {
			return out, err
		}
		for _, n := range names {
			_, ok := have[n]
			out.Secrets = append(out.Secrets, SecretInfo{Name: n, Set: ok})
		}
	}
	return out, nil
}

// SetEnabled implements core.Plugins. Turning a plugin on agrees to the permissions List last
// showed: if its files are others by now, nothing is granted. Whether it then runs is in
// PluginInfo.Error.
func (m *Manager) SetEnabled(id string, on bool) error {
	if on {
		m.mu.Lock()
		seen := ""
		if r := m.records[id]; r != nil {
			seen = r.listed
		}
		m.mu.Unlock()
		return m.Enable(id, seen)
	}
	return m.change(id, func(st *diskState) error {
		if m.isBuiltIn(id) {
			st.BuiltInOff = append(without(st.BuiltInOff, id), id)
			st.setPlaces(id, nil)
			return nil
		}
		e, err := m.entry(st, id)
		if err != nil {
			return err
		}
		e.Enabled, e.Granted, e.Hash = false, nil, ""
		st.setPlaces(id, nil)
		return nil
	})
}

// Enable turns a plugin on, agreeing to what the files with this hash ask for. "" takes the files
// as they are. Where its folders lead must also be what was last shown.
func (m *Manager) Enable(id, hash string) error {
	var seen *[]agreedPlace
	m.mu.Lock()
	if r := m.records[id]; r != nil && hash != "" && r.listed == hash {
		seen = r.places
	}
	m.mu.Unlock()
	return m.enable(id, hash, seen)
}

func (m *Manager) enable(id, hash string, seen *[]agreedPlace) error {
	return m.change(id, func(st *diskState) error {
		if m.isBuiltIn(id) {
			st.BuiltInOff = without(st.BuiltInOff, id)
			if r := m.current(id); r != nil && r.b != nil {
				return m.agree(st, id, r.b.manifest, seen)
			}
			return nil
		}
		e, err := m.entry(st, id)
		if err != nil {
			return err
		}
		b, err := m.disk.source(id, e)
		if err != nil {
			return err
		}
		if hash != "" && hash != b.hash {
			return errors.New("the plugin's files changed meanwhile; look at its permissions again")
		}
		e.Enabled, e.Granted, e.Hash = true, b.manifest.keys(), b.hash
		return m.agree(st, id, b.manifest, seen)
	})
}

// entry is id's entry in st; a folder someone copied into place gets one, turned off.
func (m *Manager) entry(st *diskState, id string) (*diskEntry, error) {
	if e := st.Plugins[id]; e != nil {
		return e, nil
	}
	if CheckID(id) == nil && m.onDisk(id) {
		st.Plugins[id] = &diskEntry{}
		return st.Plugins[id], nil
	}
	return nil, fmt.Errorf("there is no plugin %q", clip(id, 40))
}

// onDisk reports whether installed/<id> exists, with or without an entry in plugins.json.
func (m *Manager) onDisk(id string) bool {
	_, err := os.Lstat(m.disk.installed(id))
	return err == nil
}

// edit changes the plugin folder under its lock file and applies the result to what runs.
func (m *Manager) edit(id string, fn func(*diskState) error) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	err := m.disk.locked(m.ctx, func() error {
		st, err := m.disk.load()
		if err != nil {
			return err
		}
		return fn(st)
	})
	if err != nil {
		// What runs goes on. Otherwise the permissions shown must be those of the files there now.
		if r := m.current(id); r != nil && r.in == nil {
			_ = m.refresh(id, "its files or settings")
		}
		return err
	}
	return m.refresh(id, "its files or settings")
}

// adjust changes the user's choices for a plugin without loading it again: what runs goes on, with
// the new choices from its next step. fn returns the keys of the settings it changed.
func (m *Manager) adjust(id string, fn func(*diskState, *Manifest) ([]string, error)) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if !m.started {
		if err := m.scan(); err != nil {
			return err
		}
	}
	r := m.current(id)
	if r == nil {
		return fmt.Errorf("there is no plugin %q", clip(id, 40))
	}
	mf := &Manifest{}
	if r.b != nil {
		mf = r.b.manifest
	}
	return m.disk.locked(m.ctx, func() error {
		st, err := m.disk.load()
		if err != nil {
			return err
		}
		if !r.builtIn {
			if _, err := m.entry(st, id); err != nil {
				return err
			}
		}
		keys, err := fn(st, mf)
		if err == nil {
			err = m.disk.save(st)
		}
		if err != nil {
			return err
		}
		m.apply(st, id, keys...)
		return nil
	})
}

// apply gives a plugin the choices just saved in st. Call it with the plugin folder locked, so
// that an older state never follows a newer one.
func (m *Manager) apply(st *diskState, id string, changed ...string) {
	m.mu.Lock()
	var in *instance
	if r := m.records[id]; r != nil {
		r.you = st.choices(id)
		if r.loading != nil {
			r.equip(r.loading)
			r.missed = append(r.missed, changed...)
		}
		if in = r.in; in != nil {
			r.equip(in)
		}
	}
	m.mu.Unlock()
	m.publish()
	if in != nil {
		in.settingsChanged(changed)
	}
}

func (m *Manager) change(id string, fn func(*diskState) error) error {
	return m.edit(id, func(st *diskState) error {
		if err := fn(st); err != nil {
			return err
		}
		return m.disk.save(st, id)
	})
}

// Remove implements core.Plugins. The plugin's data folder stays: it may hold the user's files.
func (m *Manager) Remove(id string) error {
	if m.isBuiltIn(id) {
		return fmt.Errorf("%s comes with fazai: it can be turned off, not removed", id)
	}
	return m.edit(id, func(st *diskState) error {
		if _, err := m.entry(st, id); err != nil {
			return err
		}
		// The entry goes first: from here on nothing would run it.
		delete(st.Plugins, id)
		st.forget(id)
		if err := m.disk.settle(st, nil, []string{id}); err != nil {
			return err
		}
		old, err := m.disk.setAside(id)
		if old != "" {
			err = os.RemoveAll(old)
		}
		if err := errors.Join(err,
			m.disk.dir.Sub("secrets").Remove(id+".json", "the plugin's secrets"),
			m.disk.dir.Sub("store").Remove(id+".json", "the plugin's stored values")); err != nil {
			m.log.Error("plugin removed, but some of its files are left", "plugin", id, "err", err)
		}
		return nil
	})
}

// Install reads a plugin from a zip or folder and puts it in place, turned off unless it replaces
// one that is on and asks for nothing more. With link the folder is used where it is, and
// changes to it load by themselves: for writing plugins.
func (m *Manager) Install(path string, link bool) (Installed, error) {
	b, folder, err := readInstall(path, link)
	if err != nil {
		return Installed{}, err
	}
	return m.install(b, folder, nil)
}

// readInstall reads what Install puts in place, and the folder to link to.
func readInstall(path string, link bool) (b *bundle, folder string, err error) {
	if !filepath.IsAbs(path) {
		return nil, "", fmt.Errorf("%q isn't a full path", path)
	}
	if b, err = readSource(path); err != nil || !link {
		return b, "", err
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return nil, "", errors.New("only a folder can be linked")
	}
	return b, filepath.Clean(path), nil
}

// agreement is a yes the user already gave, to these exact files.
type agreement struct {
	replaces string        // hash of the installed version that was named, "" for none
	places   []agreedPlace // where the folders in the question led
}

const unreadable = "unreadable"

// install puts b in place. With agree it is also turned on, but only over the version the user
// was asked about.
func (m *Manager) install(b *bundle, link string, agree *agreement) (Installed, error) {
	id := b.manifest.ID
	if m.isBuiltIn(id) {
		return Installed{}, fmt.Errorf("the id %q belongs to a plugin that comes with fazai; choose another", id)
	}
	var res Installed
	err := m.edit(id, func(st *diskState) error {
		old := st.Plugins[id]
		hash := ""
		if old != nil || m.onDisk(id) {
			res.Replaced, hash = unreadable, unreadable
			e := old
			if e == nil {
				e = &diskEntry{}
			}
			if prev, err := m.disk.source(id, e); err == nil {
				res.Replaced, hash = prev.manifest.Version, prev.hash
			}
		}
		if agree != nil && agree.replaces != hash {
			return errors.New("the installed plugin changed since the user was asked; try again")
		}
		keys := b.manifest.keys()
		e := &diskEntry{Link: link}
		if agree != nil || old != nil && old.Enabled && covered(old.Granted, keys) && !needsMore(b.manifest, m.opt.Home, st.choices(id)) {
			e.Enabled, e.Granted, e.Hash = true, keys, b.hash
			res.Kept = agree == nil
		}
		if agree != nil {
			if err := m.agree(st, id, b.manifest, &agree.places); err != nil {
				return err
			}
		} else if _, err := m.placesNow(b.manifest, st.choices(id)); err != nil {
			return err // it could never be turned on
		}
		st.Plugins[id] = e
		if link == "" {
			return m.disk.put(b, func() error { return m.disk.save(st, id) })
		}
		if err := m.disk.save(st, id); err != nil {
			return err
		}
		if gone, err := m.disk.setAside(id); err == nil && gone != "" {
			_ = os.RemoveAll(gone)
		}
		return nil
	})
	if err != nil {
		return Installed{}, err
	}
	for _, i := range m.snap.Load().infos {
		if i.ID == id {
			info := cloneInfo(i)
			m.showPlaces(&info)
			res.Info, err = m.details(info)
		}
	}
	return res, err
}

// SetSecret stores a value for a plugin, or forgets it with "". It applies at once.
func (m *Manager) SetSecret(id, name, value string) error {
	if len(value) > maxSecret {
		return fmt.Errorf("the value is larger than %d KB", maxSecret>>10)
	}
	info, err := m.Info(id)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(info.Secrets, func(s SecretInfo) bool { return s.Name == name }) {
		names := make([]string, len(info.Secrets))
		for i, s := range info.Secrets {
			names[i] = s.Name
		}
		if len(names) == 0 {
			return fmt.Errorf("%s doesn't use secrets", info.Name)
		}
		return fmt.Errorf("%s doesn't use a secret called %q; it uses %s", info.Name, clip(name, 40), strings.Join(names, ", "))
	}
	return m.disk.locked(m.ctx, func() error { return m.disk.setSecret(id, name, value) })
}

// Report is what Check found out about a plugin that isn't installed.
type Report struct {
	core.PluginInfo
	Files    []string
	Warnings []string // what will not work, or couldn't be checked
}

// Check reads and compiles a plugin and loads it apart from everything: with an empty data
// folder and no way to reach files, network, programs or the screen.
func (m *Manager) Check(ctx context.Context, path string) (Report, error) {
	b, err := readSource(path)
	if err != nil {
		return Report{}, err
	}
	you, err := m.asking(b.manifest, choices{})
	if err != nil {
		return Report{}, err
	}
	rep := Report{Files: b.names(), PluginInfo: (&record{id: b.manifest.ID, b: b, home: m.opt.Home, you: you}).info(), Warnings: b.warnings()}
	in, note, err := m.dryLoad(ctx, b)
	if err != nil {
		return rep, err
	}
	if note != "" {
		rep.Warnings = append(rep.Warnings, note)
	}
	if m.isBuiltIn(b.manifest.ID) {
		rep.Warnings = append(rep.Warnings, "a plugin that comes with fazai has this id, so it can't be installed")
	}
	for _, d := range in.tools {
		if m.reserved[d.full] {
			return rep, fmt.Errorf("fazai already has a tool called %s; choose another name", d.full)
		}
		rep.Tools = append(rep.Tools, d.full)
	}
	if p := in.matches.Load(); p != nil {
		for _, pm := range *p {
			rep.Phrases = append(rep.Phrases, pm.src)
		}
	}
	return rep, nil
}

// dryLoad runs main.lua cut off from the outside. A plugin that reads the user's files while it
// loads can't be judged this way: that is a note, not an error.
func (m *Manager) dryLoad(ctx context.Context, b *bundle) (*instance, string, error) {
	in, err := m.newInstance(b, true)
	if err != nil {
		return nil, "", err
	}
	defer in.stop()
	err = in.load(ctx)
	switch {
	case err == nil:
		return in, "", nil
	case ctx.Err() != nil:
		return nil, "", ctx.Err()
	case in.hung.Load():
		return nil, "", errors.New("main.lua doesn't end")
	case in.files.denied:
		return in, "it uses files outside its own folder while it loads, so loading couldn't be tried", nil
	}
	var le *lua.Error
	if errors.As(err, &le) && le.Traceback != "" {
		return nil, "", fmt.Errorf("main.lua fails: %s\n%s", in.errText(err), clip(le.Traceback, 2000))
	}
	return nil, "", fmt.Errorf("main.lua fails: %s", in.errText(err))
}

// Pack writes a plugin's folder as a zip others can install.
func Pack(path string, w io.Writer) (Report, error) {
	b, err := readSource(path)
	if err != nil {
		return Report{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Report{}, err
	}
	rep := Report{Files: b.names(), PluginInfo: (&record{id: b.manifest.ID, b: b, home: home}).info(), Warnings: b.warnings()}
	return rep, writeZip(w, b.files)
}
