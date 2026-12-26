package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/permtext"
)

// Which folders and files a plugin may use: what plugin.json lists, what is in its settings of
// type paths, and what the user let it have, less what the user switched off. All of it becomes
// one access, which the plugin's file functions look at on every use, so a change counts at once,
// also for a call that is under way.

// choices are the user's own for one plugin, from plugins.json.
type choices struct {
	folders  []userFolder
	off      []string      // folders switched off, as full paths
	places   []agreedPlace // where the plugin's own folders led at the yes
	settings map[string]json.RawMessage
}

// access never changes; another one takes its place.
type access struct {
	grants []grant
	off    []string
}

type grantFrom uint8

const (
	fromPermissions grantFrom = iota // permissions.read and write
	fromSetting                      // a setting of type paths
	fromUser                         // fazai.allow and SetFolder
)

type grant struct {
	path  string // full and clean
	shown string // for people
	from  grantFrom
	write bool
	file  bool // path is one file, not a folder
	own   bool // the plugin's own folder: nothing limits it
	// user is set for what the user named: it counts also inside a folder that is switched off.
	// Without it the path is from plugin.json.
	user bool
	// It counts only while it leads to real, which is that folder: see agreedPlace and userFolder.
	real     string
	id       string
	settings bool // see agreedPlace
}

// pathEntry is one path in the saved value of a setting. It keeps what the user agreed to, so
// that a new version of the plugin can't make more of it by declaring the setting differently.
type pathEntry struct {
	Path    string          `json:"path"`           // full, or as in plugin.json with Default
	Real    string          `json:"real,omitempty"` // as in userFolder; "" gives no access
	ID      string          `json:"id,omitempty"`   // as in userFolder
	Access  core.PathAccess `json:"access"`
	File    bool            `json:"file,omitempty"`
	Default bool            `json:"default,omitempty"` // it stayed from the default: agreed to as a permission
}

var accessOrder = []core.PathAccess{core.PathNone, core.PathRead, core.PathWrite}

func wider(a, b core.PathAccess) bool {
	return slices.Index(accessOrder, a) > slices.Index(accessOrder, b)
}

// expandHome is the full path of one written for a person or in a plugin.json; false when it isn't
// one of this system, or one fazai doesn't take here.
func expandHome(home, p string) (string, bool) {
	if checkName(p) != nil {
		return "", false
	}
	p = filepath.FromSlash(p)
	if rest, ok := strings.CutPrefix(p, "~"+string(filepath.Separator)); ok {
		p = filepath.Join(home, rest)
	}
	return filepath.Clean(p), filepath.IsAbs(p)
}

// entries is the list in effect: raw when it is one, else the default.
func (s *Setting) entries(home string, raw json.RawMessage) []pathEntry {
	var saved []pathEntry
	if raw != nil && json.Unmarshal(raw, &saved) == nil && saved != nil && len(saved) <= maxPaths &&
		!slices.ContainsFunc(saved, func(e pathEntry) bool {
			_, ok := expandHome(home, e.Path)
			return !ok || !plainText(e.Path) || !slices.Contains(accessOrder, e.Access)
		}) {
		return saved
	}
	out := []pathEntry{}
	for _, p := range s.def.([]string) {
		if _, ok := expandHome(home, p); ok { // else it is a path of another system
			out = append(out, pathEntry{Path: p, Access: s.Access, File: s.Files, Default: true})
		}
	}
	return out
}

func shownPaths(home string, list []pathEntry) []string {
	out := make([]string, len(list))
	for i, e := range list {
		full, _ := expandHome(home, e.Path)
		out[i] = tilde(home, full)
	}
	return out
}

// markMissing fills in Missing from the disk as it is now.
func markMissing(home string, list []core.PluginSetting) {
	for i := range list {
		paths, _ := list[i].Value.([]string)
		for _, p := range paths {
			if full, ok := expandHome(home, p); ok {
				if _, err := os.Stat(full); errors.Is(err, fs.ErrNotExist) {
					list[i].Missing = append(list[i].Missing, p)
				}
			}
		}
	}
}

// narrower reports whether the user agreed to less for e than the setting says now.
func (s *Setting) narrower(e pathEntry) bool {
	return s.Access != core.PathNone && (wider(s.Access, e.Access) || e.File && !s.Files)
}

// needsMore reports whether a list of the user would get more access than they agreed to: then the
// plugin has to be turned on again, as for a new permission.
func needsMore(mf *Manifest, home string, you choices) bool {
	for i := range mf.Settings {
		s := &mf.Settings[i]
		if s.Type == core.SettingPaths && slices.ContainsFunc(s.entries(home, you.settings[s.Key]), s.narrower) {
			return true
		}
	}
	return false
}

// accessOf works out what a plugin may use. With asked it is what turning the plugin on would
// allow; otherwise a list never gives more than the user agreed to for it.
func accessOf(mf *Manifest, home string, you choices, asked bool) *access {
	a := &access{off: you.off}
	for _, l := range []struct {
		list  []string
		write bool
	}{{mf.Permissions.Read, false}, {mf.Permissions.Write, true}} {
		for _, p := range l.list {
			if full, ok := expandHome(home, p); ok {
				at := you.place(full)
				a.grants = append(a.grants, grant{path: full, shown: tilde(home, full), write: l.write, real: at.Real, id: at.ID, settings: at.Settings})
			}
		}
	}
	for i := range mf.Settings {
		s := &mf.Settings[i]
		if s.Type != core.SettingPaths {
			continue
		}
		for _, e := range s.entries(home, you.settings[s.Key]) {
			acc, file := s.Access, s.Files
			if !asked {
				if wider(acc, e.Access) {
					acc = e.Access
				}
				file = file || e.File
			}
			if acc == core.PathNone {
				continue
			}
			full, _ := expandHome(home, e.Path)
			g := grant{path: full, shown: tilde(home, full), from: fromSetting,
				write: acc == core.PathWrite, file: file, user: !e.Default, real: e.Real, id: e.ID}
			if e.Default {
				at := you.place(full)
				g.real, g.id, g.settings = at.Real, at.ID, at.Settings
			}
			a.grants = append(a.grants, g)
		}
	}
	for _, f := range you.folders {
		a.grants = append(a.grants, grant{path: f.Path, shown: tilde(home, f.Path), from: fromUser, write: f.Write, user: true, real: f.Real, id: f.ID})
	}
	return a
}

// blocked is the switched-off folder that keeps g from reaching full, or "". The user's own
// choices count inside one: the closest to the path decides.
func (a *access) blocked(g *grant, full string) string {
	for _, o := range a.off {
		if inside(o, full) && !(g.user && inside(o, g.path)) {
			return o
		}
	}
	return ""
}

func (a *access) works(g *grant) bool { return a.blocked(g, g.path) == "" }

// at finds what gives access to exactly this path.
func (a *access) at(from grantFrom, full string) *grant {
	var found *grant
	for i := range a.grants {
		if g := &a.grants[i]; g.from == from && samePath(g.path, full) && (found == nil || g.write) {
			found = g
		}
	}
	return found
}

// folderList is PluginInfo.Folders. A path that is in one of the settings is shown there alone.
func (a *access) folderList() []core.PluginFolder {
	var out []core.PluginFolder
	var seen []string
	add := func(g *grant, f core.PluginFolder) {
		if !slices.ContainsFunc(seen, func(p string) bool { return samePath(p, g.path) }) && a.at(fromSetting, g.path) == nil {
			seen = append(seen, g.path)
			out = append(out, f)
		}
	}
	for i := range a.grants {
		g := &a.grants[i]
		if g.from != fromPermissions {
			continue
		}
		g = a.at(fromPermissions, g.path) // the one that may write, when there are two
		f := core.PluginFolder{Path: g.shown, On: a.works(g), Write: g.write}
		if u := a.at(fromUser, g.path); u != nil {
			f.Write = u.write || f.On && g.write
			f.On = true
		}
		add(g, f)
	}
	for i := range a.grants {
		if g := &a.grants[i]; g.from == fromUser {
			add(g, core.PluginFolder{Path: g.shown, On: true, Write: g.write, Added: true})
		}
	}
	return out
}

// takesFolders reports whether adding a folder makes sense for a plugin.
func takesFolders(mf *Manifest, you choices) bool {
	return mf.Folders || len(mf.Permissions.Read)+len(mf.Permissions.Write)+len(you.folders) > 0
}

// sentences says in plain words what a plugin may do, given what the user chose. asked is as in
// accessOf.
func sentences(mf *Manifest, home string, you choices, asked bool) []string {
	a := accessOf(mf, home, you, asked)
	type kind struct{ write, file, user bool }
	paths := map[kind][]permtext.Place{}
	for i := range a.grants {
		g := &a.grants[i]
		if !a.works(g) {
			continue
		}
		k := kind{g.write, g.file, g.user}
		more := slices.ContainsFunc(a.grants, func(o grant) bool {
			return !g.write && o.write && o.file == g.file && samePath(o.path, g.path) && a.works(&o)
		})
		shown := permtext.Place{Path: g.shown, Leads: leads(home, g.path, g.real), Settings: g.settings}
		if !more && !slices.Contains(paths[k], shown) {
			paths[k] = append(paths[k], shown)
		}
	}
	out := mf.Permissions.sentences(paths[kind{}], paths[kind{write: true}])
	line := func(k kind, list []permtext.Place, after string) {
		if len(list) > 0 {
			out = append(out, filesLine(k.write, k.file, after, list))
		}
	}
	for _, k := range []kind{{file: true}, {file: true, write: true}} {
		line(k, paths[k], "")
	}
	for _, k := range []kind{{user: true}, {user: true, write: true}, {user: true, file: true}, {user: true, file: true, write: true}} {
		line(k, paths[k], ", which you allowed")
	}
	// Turning a plugin on also agrees to the defaults it isn't using now.
	for i := range mf.Settings {
		s := &mf.Settings[i]
		if s.Type != core.SettingPaths || s.Access == core.PathNone {
			continue
		}
		now := shownPaths(home, s.entries(home, you.settings[s.Key]))
		later := slices.DeleteFunc(shownPaths(home, s.entries(home, nil)), func(p string) bool { return slices.Contains(now, p) })
		line(kind{write: s.Access == core.PathWrite, file: s.Files}, plainPlaces(later), ", once you set “"+s.Label+"” back to its default")
	}
	var not []string
	for _, o := range a.off {
		if slices.ContainsFunc(a.grants, func(g grant) bool {
			return !g.file && a.works(&g) && !samePath(g.path, o) && inside(g.path, o)
		}) && a.at(fromUser, o) == nil {
			not = append(not, tilde(home, o))
		}
	}
	if len(not) > 0 {
		out = append(out, permtext.List("But nothing in ", "But nothing in these folders", ", which you switched off", plainPlaces(not)))
	}
	return out
}

// filesLine says what a plugin may do with places.
func filesLine(write, file bool, after string, places []permtext.Place) string {
	what := "Read"
	if write {
		what = "Read, change and delete"
	}
	if file {
		return permtext.List(what+" only these files: ", what+" only these files", after, places)
	}
	heading := what + " files in"
	if after != "" {
		heading += " these folders"
	}
	return permtext.List(what+" files in ", heading, after, places)
}

func plainPlaces(paths []string) []permtext.Place {
	out := make([]permtext.Place, len(paths))
	for i, p := range paths {
		out[i].Path = p
	}
	return out
}

// offAt is the switched-off folder that holds target, the real place of what g is about to open,
// or "". Folders are compared by what they are, so other spellings, links and mounts don't help.
// dir is the real folder of g.
func (a *access) offAt(g *grant, target, dir string) string {
	if len(a.off) == 0 || g.own || g.user && g.file {
		return ""
	}
	infos := make([]os.FileInfo, len(a.off))
	for i, o := range a.off {
		infos[i], _ = os.Stat(o)
	}
	for p := target; !(g.user && p == dir); p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil {
			for i, o := range infos {
				if o != nil && os.SameFile(o, info) {
					return a.off[i]
				}
			}
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	return ""
}

// The changes to a plugin's folders and lists, on what plugins.json has.

var errPathsChanged = errors.New("the paths changed while you were asked")

func (st *diskState) choices(id string) choices {
	return choices{folders: st.Folders[id], off: st.FoldersOff[id], places: st.Places[id], settings: st.Settings[id]}
}

func (st *diskState) forget(id string) {
	delete(st.Folders, id)
	delete(st.FoldersOff, id)
	st.setPlaces(id, nil)
	delete(st.Settings, id)
}

func (st *diskState) setValue(id, key string, raw json.RawMessage) {
	vals := map[string]json.RawMessage{}
	for k, v := range st.Settings[id] {
		vals[k] = v
	}
	if vals[key] = raw; raw == nil {
		delete(vals, key)
	}
	if st.Settings == nil {
		st.Settings = map[string]map[string]json.RawMessage{}
	}
	if st.Settings[id] = vals; len(vals) == 0 {
		delete(st.Settings, id)
	}
}

func (st *diskState) switchFolder(id, full string, off bool) {
	list := slices.DeleteFunc(slices.Clone(st.FoldersOff[id]), func(o string) bool { return samePath(o, full) })
	if off {
		list = append(list, full)
	}
	if st.FoldersOff == nil {
		st.FoldersOff = map[string][]string{}
	}
	if st.FoldersOff[id] = list; len(list) == 0 {
		delete(st.FoldersOff, id)
	}
}

// dropFolder forgets a folder the user added, by its name or by where it leads.
func (st *diskState) dropFolder(id, full string) bool {
	return st.dropFolders(id, func(o userFolder) bool { return samePath(o.Path, full) || samePath(o.Real, full) })
}

func (st *diskState) dropFolders(id string, which func(userFolder) bool) bool {
	left := slices.DeleteFunc(slices.Clone(st.Folders[id]), which)
	had := len(left) < len(st.Folders[id])
	if had {
		if st.Folders[id] = left; len(left) == 0 {
			delete(st.Folders, id)
		}
	}
	return had
}

func (st *diskState) addFolder(id string, f userFolder) error {
	list := slices.DeleteFunc(slices.Clone(st.Folders[id]), func(o userFolder) bool { return samePath(o.Path, f.Path) })
	if len(list) >= maxUserFolders {
		return fmt.Errorf("it already has %d folders", maxUserFolders)
	}
	if st.Folders == nil {
		st.Folders = map[string][]userFolder{}
	}
	st.Folders[id] = append(list, f)
	return nil
}

// turnOnFolder lets id use a folder. One the plugin asks for is switched back on, unless the user
// wants more or less than it asks for, or a folder around it stays off: those are the user's own
// choice, and need check, which looks at the disk.
// asked is where it led when the user was asked, nil when it wasn't a question.
func (m *Manager) turnOnFolder(st *diskState, id string, mf *Manifest, full string, write bool, asked *agreedPlace, check func() (userFolder, error)) error {
	if d := accessOf(mf, m.opt.Home, st.choices(id), false).at(fromPermissions, full); d != nil {
		if !d.write || write {
			p, err := m.placeNow(full, false)
			if err != nil {
				return err
			}
			if asked != nil && (p.Real != asked.Real || p.ID != asked.ID) {
				return errFolderChanged
			}
			st.setPlace(id, p)
		}
		st.switchFolder(id, full, d.write && !write)
		if d.write == write {
			st.dropFolder(id, full)
			if accessOf(mf, m.opt.Home, st.choices(id), false).works(d) {
				return nil
			}
		}
	}
	f, err := check()
	if err != nil {
		return err
	}
	if asked != nil && (f.Real != asked.Real || f.ID != asked.ID) {
		return errFolderChanged
	}
	return st.addFolder(id, f)
}

var errFolderChanged = errors.New("the folder changed while you were asked")

// folderPlace is where a folder leads that is about to be turned on: one of the plugin's own, or
// one the user names, which has to pass more.
func (m *Manager) folderPlace(mf *Manifest, you choices, full string, write bool) (agreedPlace, error) {
	if d := accessOf(mf, m.opt.Home, you, false).at(fromPermissions, full); d != nil && d.write == write {
		return m.placeNow(full, false)
	}
	f, err := m.checkUserPath(full, false, write)
	return agreedPlace{Path: f.Path, Real: f.Real, ID: f.ID}, err
}

// SetFolder implements core.Plugins.
func (m *Manager) SetFolder(id, path string, on, write bool) error {
	return m.setFolder(id, path, on, write, nil)
}

func (m *Manager) setFolder(id, path string, on, write bool, asked *agreedPlace) error {
	if err := checkName(path); err != nil && plainText(path) {
		return err
	}
	full, ok := expandHome(m.opt.Home, path)
	if !ok || !plainText(path) {
		return errors.New("the folder must be a full path, or start with ~/")
	}
	return m.adjust(id, func(st *diskState, mf *Manifest) ([]string, error) {
		now := accessOf(mf, m.opt.Home, st.choices(id), false)
		listed := now.at(fromSetting, full)
		if on {
			if listed != nil && now.works(listed) && (listed.write || !write) && listed.moved(realPath(listed.path)) == nil {
				return nil, nil
			}
			return nil, m.turnOnFolder(st, id, mf, full, write, asked, func() (userFolder, error) { return m.checkUserPath(full, false, write) })
		}
		switch {
		case listed != nil:
			return nil, fmt.Errorf("%s is in one of the settings of %s: take it out there", listed.shown, mf.Name)
		case now.at(fromPermissions, full) != nil:
			st.switchFolder(id, full, true)
			st.dropFolder(id, full)
		case !st.dropFolder(id, full):
			return nil, fmt.Errorf("%s isn't one of the folders of this plugin", tilde(m.opt.Home, full))
		}
		return nil, nil
	})
}

// checkUserPath is checkUserFolder with what this Manager knows.
func (m *Manager) checkUserPath(full string, file, write bool) (userFolder, error) {
	f, err := checkUserPath(m.opt.Home, m.private, full, file)
	if err != nil {
		return f, err
	}
	a := &fileAccess{home: m.opt.Home, only: m.opt.only, programs: programFolders(m.opt.Environ(), m.opt.Home), links: m.linkFolders}
	if err := a.checkGrant(f.Path, f.Real); err != nil {
		return f, err
	}
	if f.Write = write; write {
		err = a.checkTarget(f.Real)
	}
	return f, err
}

// setPaths gives a setting of type paths a new list, nil for the default. Everything new is the
// user's yes and is checked as such; one bad path refuses the whole change. What leaves the list
// has no access left by another way under the same name. asked is where the new ones led when the
// user was asked, nil when it wasn't a question.
func (m *Manager) setPaths(st *diskState, id string, mf *Manifest, s *Setting, value any, asked []agreedPlace) error {
	home := m.opt.Home
	before := s.entries(home, st.choices(id).settings[s.Key])
	expected := func(full, real, id string) bool {
		return asked == nil || slices.ContainsFunc(asked, func(p agreedPlace) bool { return p.Path == full && p.Real == real && p.ID == id })
	}
	// agree keeps where a default leads that comes back into the list.
	agree := func(e pathEntry) error {
		full, _ := expandHome(home, e.Path)
		if s.Access == core.PathNone {
			return nil
		}
		p, err := m.placeNow(full, s.Files)
		if err != nil {
			return err
		}
		if !expected(full, p.Real, p.ID) {
			return errPathsChanged
		}
		st.setPlace(id, p)
		return nil
	}
	if value == nil {
		for _, e := range s.entries(home, nil) {
			if !slices.ContainsFunc(before, func(b pathEntry) bool { return b.Default && b.Path == e.Path }) {
				if err := agree(e); err != nil {
					return err
				}
			}
		}
		st.setValue(id, s.Key, nil)
	} else {
		want, ok := PathValue(value)
		if !ok {
			return errors.New("it must be a list of paths")
		}
		list, defaults := []pathEntry{}, s.entries(home, nil)
		a := accessOf(mf, home, st.choices(id), false)
		for _, p := range want {
			if err := checkName(p); err != nil && plainText(p) && len(p) <= 1024 {
				return err
			}
			full, ok := expandHome(home, p)
			if !ok || !plainText(p) || len(p) > 1024 {
				return fmt.Errorf("%q must be a full path, or start with ~/", clip(cleanLine(p, 200), 80))
			}
			same := func(e pathEntry) bool { f, _ := expandHome(home, e.Path); return samePath(f, full) }
			if slices.ContainsFunc(list, same) {
				continue
			}
			if i := slices.IndexFunc(before, same); i >= 0 {
				list = append(list, before[i]) // also when it is gone from the disk
				continue
			}
			if i := slices.IndexFunc(defaults, same); i >= 0 && a.blocked(&grant{path: full}, full) == "" {
				if err := agree(defaults[i]); err != nil {
					return err
				}
				list = append(list, defaults[i])
				continue
			}
			e := pathEntry{Path: full, Access: s.Access, File: s.Files}
			if s.Access != core.PathNone {
				f, err := m.checkUserPath(full, s.Files, s.Access == core.PathWrite)
				if errors.Is(err, errDenied) {
					return err // it names the path
				}
				if err != nil {
					return fmt.Errorf("can't add %s: %w", tilde(home, full), err)
				}
				if !expected(full, f.Real, f.ID) {
					return errPathsChanged
				}
				e.Real, e.ID = f.Real, f.ID
			}
			list = append(list, e)
		}
		if len(list) > maxPaths {
			return fmt.Errorf("it takes %d paths at most", maxPaths)
		}
		raw, err := json.Marshal(list)
		if err != nil {
			return err
		}
		st.setValue(id, s.Key, raw)
	}
	if s.Access == core.PathNone {
		return nil
	}
	now := accessOf(mf, home, st.choices(id), false)
	for _, e := range before {
		full, _ := expandHome(home, e.Path)
		if now.at(fromSetting, full) != nil {
			continue
		}
		st.dropFolder(id, full)
		if now.at(fromPermissions, full) != nil {
			st.switchFolder(id, full, true)
		}
	}
	for i := range now.grants {
		// The list says it now, so it isn't kept twice.
		g := &now.grants[i]
		if u := now.at(fromUser, g.path); g.from == fromSetting && u != nil && now.works(g) && (g.write || !u.write) && (g.real == "" || g.real == u.real && g.id == u.id) {
			st.dropFolders(id, func(o userFolder) bool { return samePath(o.Path, g.path) })
		}
	}
	return nil
}

// agree makes the user's lists what the settings say now, and keeps where the plugin's own folders
// lead, after a yes to exactly that. seen is where they led in the question, nil when none was shown.
func (m *Manager) agree(st *diskState, id string, mf *Manifest, seen *[]agreedPlace) error {
	lookAgain()
	now, err := m.placesNow(mf, st.choices(id))
	if err != nil && !m.isBuiltIn(id) {
		return err
	}
	if seen != nil && !samePlaces(*seen, now) {
		return errPlacesChanged
	}
	st.setPlaces(id, now)
	for i := range mf.Settings {
		s := &mf.Settings[i]
		raw := st.Settings[id][s.Key]
		if s.Type != core.SettingPaths || raw == nil {
			continue
		}
		list := s.entries(m.opt.Home, raw)
		if !slices.ContainsFunc(list, s.narrower) {
			continue
		}
		for i := range list {
			e := &list[i]
			if !s.narrower(*e) {
				continue
			}
			if !e.Default {
				// One that fails stays in the list without access.
				f, err := m.checkUserPath(e.Path, s.Files, s.Access == core.PathWrite)
				if err != nil || e.Real != "" && e.Real != f.Real || e.ID != "" && e.ID != f.ID {
					f.Real, f.ID = "", ""
				}
				e.Real, e.ID = f.Real, f.ID
			}
			e.Access, e.File = s.Access, s.Files
		}
		raw, err := json.Marshal(list)
		if err != nil {
			return err
		}
		st.setValue(id, s.Key, raw)
	}
	return nil
}
