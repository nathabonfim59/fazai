package plugin

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

// What the user agrees to for a folder is the folder, not its name. For those of plugin.json, and
// the defaults of settings of type paths, that is kept here at the yes that turns the plugin on.

// agreedPlace is where a path led at the yes.
type agreedPlace struct {
	Path string `json:"path"` // full
	Real string `json:"real"`
	// ID is as in userFolder. It is also "" for a folder that wasn't there yet.
	ID string `json:"id,omitempty"`
	// Settings is set when other programs keep their settings there, which the question says.
	Settings bool `json:"settings,omitempty"`
}

var errPlacesChanged = errors.New("its folders lead somewhere else than when you were asked; look at its permissions again")

// placeNow finds where a path of plugin.json leads, and refuses what no yes can give.
func (m *Manager) placeNow(path string, file bool) (agreedPlace, error) {
	lookAgain()
	return m.placeOf(path, file)
}

func (m *Manager) placeOf(path string, file bool) (agreedPlace, error) {
	return findPlace(m.opt.Home, m.private, []string{m.opt.StateDir, m.opt.ConfigDir}, path, file)
}

func findPlace(home string, private, protected []string, path string, file bool) (agreedPlace, error) {
	if err := checkName(path); err != nil {
		return agreedPlace{}, err
	}
	p := agreedPlace{Path: path, Real: realPath(path)}
	if why := keyLimits(home, private, path, p.Real); why != "" {
		at := tilde(home, path)
		if to := leads(home, path, p.Real); to != "" {
			at += ", which leads to " + to + ","
		}
		return agreedPlace{}, fmt.Errorf("%w: %s %s", errDenied, at, why)
	}
	if err := newFileAccess(home, "", "", protected).checkGrant(tilde(home, path), p.Real); err != nil {
		return agreedPlace{}, err
	}
	p.ID = placeID(p.Real, file)
	homes := []string{home, realPath(home)}
	for _, n := range []string{p.Path, p.Real} {
		why := offLimitsName(runtime.GOOS, homes, private, n)
		p.Settings = p.Settings || why == whyPrograms || why == whyOthers
	}
	return p, nil
}

// placeID is what is kept of a real path besides the path. Programs save a file by replacing it, so
// for a file it is the folder it is in.
func placeID(real string, file bool) string {
	if file {
		real = filepath.Dir(real)
	}
	id, _ := winsys.PlaceID(real) // without one the path has to do
	return id
}

// leads is where path really is, for people, or "" when its name says so already.
func leads(home, path, real string) string {
	if rel, ok := below(runtime.GOOS, home, path, false); ok && samePath(filepath.Join(realPath(home), filepath.Join(rel...)), real) {
		return ""
	}
	if real == "" || samePath(path, real) {
		return ""
	}
	if to := tilde(home, real); to != real {
		return to
	}
	return tilde(realPath(home), real)
}

// placesNow is what a yes to the plugin agrees to: where each of its own folders leads. What the
// user switched off isn't part of it. Before a yes counts, call lookAgain.
func (m *Manager) placesNow(mf *Manifest, you choices) ([]agreedPlace, error) {
	a := accessOf(mf, m.opt.Home, you, true)
	var out []agreedPlace
	var errs []error
	for i := range a.grants {
		g := &a.grants[i]
		if g.user || !a.works(g) || slices.ContainsFunc(out, func(p agreedPlace) bool { return samePath(p.Path, g.path) }) {
			continue
		}
		p, err := m.placeOf(g.path, g.file)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, p)
	}
	return out, errors.Join(errs...)
}

// asking is what the user chose for a plugin, with the places a yes would agree to now.
func (m *Manager) asking(mf *Manifest, you choices) (choices, error) {
	var err error
	you.places, err = m.placesNow(mf, you)
	return you, err
}

func (c *choices) place(full string) agreedPlace {
	if i := slices.IndexFunc(c.places, func(p agreedPlace) bool { return samePath(p.Path, full) }); i >= 0 {
		return c.places[i]
	}
	return agreedPlace{}
}

func samePlaces(a, b []agreedPlace) bool {
	return len(a) == 0 && len(b) == 0 || reflect.DeepEqual(a, b)
}

func (st *diskState) setPlace(id string, p agreedPlace) {
	list := slices.DeleteFunc(slices.Clone(st.Places[id]), func(o agreedPlace) bool { return samePath(o.Path, p.Path) })
	st.setPlaces(id, append(list, p))
}

func (st *diskState) setPlaces(id string, list []agreedPlace) {
	if st.Places = maps.Clone(st.Places); st.Places == nil { // it can be shared with what was read
		st.Places = map[string][]agreedPlace{}
	}
	if st.Places[id] = list; len(list) == 0 {
		delete(st.Places, id)
	}
}

// moved reports whether g leads to another place now than the user agreed to. A folder that isn't
// there can still be made. real is where it leads, as the caller found it and goes on to use it: looked
// up twice, a link could answer differently each time.
func (g *grant) moved(real string) error {
	if g.real == "" {
		return errors.New("you haven't agreed yet to where it leads")
	}
	if !samePath(g.real, real) {
		return errors.New("leads somewhere else since you allowed it")
	}
	if g.id == "" {
		return nil
	}
	at := real
	if g.file {
		at = filepath.Dir(real)
	}
	if _, err := os.Lstat(at); errors.Is(err, os.ErrNotExist) && !g.user {
		return nil
	}
	if id, err := winsys.PlaceID(at); err != nil || id != g.id {
		return errors.New("is another folder than the one you allowed")
	}
	return nil
}

// agreeBuiltIns keeps where the folders of the plugins that come with fazai lead, the first time
// each is there: those plugins are on without a question. Call it with the plugin folder locked.
func (m *Manager) agreeBuiltIns() error {
	lookAgain()
	st, err := m.disk.load()
	if err != nil {
		return err
	}
	added := false
	for _, id := range m.builtInIDs() {
		r := m.readBuiltIn(id, st)
		if r.b == nil || !r.enabled {
			continue
		}
		now, err := m.placesNow(r.b.manifest, r.you)
		if err != nil {
			m.log.Warn("a plugin that comes with fazai doesn't get all of its folders", "plugin", id, "err", err)
		}
		for _, p := range now {
			if r.you.place(p.Path).Real == "" {
				st.setPlace(id, p)
				added = true
			}
		}
	}
	if !added {
		return nil
	}
	return m.disk.save(st)
}

// made keeps which folder it is that fazai just made for a plugin, in a place the user agreed to.
func (m *Manager) made(id string, g *grant, made string) error {
	return m.disk.locked(m.ctx, func() error {
		st, err := m.disk.load()
		if err != nil {
			return err
		}
		you := st.choices(id)
		p := you.place(g.path)
		if p.Real != g.real || p.ID != g.id {
			return errPlacesChanged
		}
		p.ID = made
		st.setPlace(id, p)
		if err := m.disk.save(st); err != nil {
			return err
		}
		m.apply(st, id)
		return nil
	})
}
