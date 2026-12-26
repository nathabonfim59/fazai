package plugin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// guarded is the Manager for whoever is at the other end of the socket. What gives a plugin more
// than it has is asked when a command wants it (tools.Guard); the rest is as in local.
type guarded struct{ local }

var errOwnPlugin = errors.New("a plugin can't change itself while its own command runs")

// ask puts c to the user when a command wants it.
func (g guarded) ask(ctx context.Context, id string, c tools.Change) error {
	from := ipc.Origin(ctx)
	// Loading the plugin again would wait for the very command that waits for it.
	if from.Command != nil && from.Command.Plugin == id {
		return errOwnPlugin
	}
	return tools.Guard(ctx, from, c)
}

func mayText(mf *Manifest, home string, you choices) string {
	s := sentences(mf, home, you, true)
	if len(s) == 0 {
		return "It asks for no permissions."
	}
	return "It will be allowed to:\n• " + strings.Join(s, "\n• ")
}

func (g guarded) Install(ctx context.Context, path string, link bool) (out Installed, err error) {
	m := g.m
	b, folder, err := readInstall(path, link)
	if err != nil {
		return out, err
	}
	mf := b.manifest
	you, err := m.asking(mf, m.choices(mf.ID))
	if err != nil {
		return out, err
	}
	detail := fmt.Sprintf("“%s”, id %s, version %s, from %s.\n", mf.Name, mf.ID, mf.Version, tilde(m.opt.Home, path))
	title := "Installing the plugin " + mf.Name
	if r := m.current(mf.ID); r != nil {
		title = "Replacing the plugin " + mf.Name
		detail += "It takes the place of the plugin with this id. "
	}
	if link {
		detail += "Its folder is used where it is, so what changes there later counts too. "
	}
	if g.keeps(mf) {
		detail += "It is on, and the new files run at once.\n" + mayText(mf, m.opt.Home, you)
	} else {
		detail += "It stays off until you turn it on."
	}
	err = g.ask(ctx, mf.ID, tools.Change{Title: cleanLine(title, maxTitle), Detail: detail, Run: func(context.Context) (err error) {
		out, err = m.install(b, folder, nil)
		return err
	}})
	return out, err
}

// keeps reports whether a plugin is on now, so that a new version may stay on.
func (g guarded) keeps(mf *Manifest) bool {
	r := g.m.current(mf.ID)
	return r != nil && r.enabled
}

func (g guarded) Enable(ctx context.Context, id, hash string) error {
	m := g.m
	r := m.current(id)
	if r == nil || r.b == nil { // nothing to show; this says what is wrong
		if ipc.Origin(ctx).Ours {
			return fmt.Errorf("there is no plugin %q that can be turned on", clip(id, 40))
		}
		return m.Enable(id, hash)
	}
	if !ipc.Origin(ctx).Ours {
		return m.Enable(id, hash)
	}
	if hash == "" {
		hash = r.b.hash
	}
	if hash != r.b.hash {
		return errors.New("the plugin's files changed meanwhile; look at its permissions again")
	}
	mf := r.b.manifest
	you, err := m.asking(mf, m.choices(id))
	if err != nil {
		return err
	}
	return g.ask(ctx, id, tools.Change{
		Title:  cleanLine("Turning on the plugin "+mf.Name, maxTitle),
		Detail: fmt.Sprintf("“%s”, id %s, version %s.\n%s\n%s", mf.Name, mf.ID, mf.Version, mayText(mf, m.opt.Home, you), SeesRequests),
		Run:    func(context.Context) error { return m.enable(id, hash, &you.places) },
	})
}

func (g guarded) SetFolder(ctx context.Context, id, path string, on, write bool) error {
	m := g.m
	run := func(context.Context) error { return m.SetFolder(id, path, on, write) }
	r := m.current(id)
	if !on || r == nil || r.b == nil || !ipc.Origin(ctx).Ours {
		return run(ctx)
	}
	if err := checkName(path); err != nil && plainText(path) {
		return err
	}
	full, ok := expandHome(m.opt.Home, path)
	if !ok || !plainText(path) {
		return errors.New("the folder must be a full path, or start with ~/")
	}
	f, err := m.folderPlace(r.b.manifest, m.choices(id), full, write)
	if err != nil {
		return err
	}
	name := cleanLine(r.b.manifest.Name, 60)
	title, what := "Letting "+name+" read a folder", "read"
	if write {
		title, what = "Letting "+name+" change a folder", "read AND CHANGE the files in"
	}
	return g.ask(ctx, id, tools.Change{Title: title,
		Detail: fmt.Sprintf("Let %s %s %s, from now on.%s", name, what, tilde(m.opt.Home, f.Path), leadsTo(m.opt.Home, f.Path, f.Real)),
		Run:    func(context.Context) error { return m.setFolder(id, path, true, write, &f) }})
}

func leadsTo(home, path, real string) string {
	if to := leads(home, path, real); to != "" {
		return "\nIt leads to " + to
	}
	return ""
}

// SetSetting asks for a list of paths that would hold more than it does now: being on it is what
// gives the plugin access. Any other setting is only the plugin's own.
func (g guarded) SetSetting(ctx context.Context, id, key string, value any) error {
	m := g.m
	run := func(context.Context) error { return m.SetSetting(id, key, value) }
	r := m.current(id)
	if r == nil || r.b == nil || !ipc.Origin(ctx).Ours {
		return run(ctx)
	}
	mf := r.b.manifest
	i := slices.IndexFunc(mf.Settings, func(s Setting) bool { return s.Key == key })
	if i < 0 || mf.Settings[i].Type != core.SettingPaths || mf.Settings[i].Access == core.PathNone {
		return run(ctx)
	}
	s := &mf.Settings[i]
	added, at, err := m.addedPaths(s, id, value)
	if err != nil {
		return err
	}
	if len(added) == 0 {
		return run(ctx)
	}
	name, what := cleanLine(mf.Name, 60), "read"
	if s.Access == core.PathWrite {
		what = "read AND CHANGE the files in"
	}
	return g.ask(ctx, id, tools.Change{Title: "Letting " + name + " use more files",
		Detail: fmt.Sprintf("Let %s %s these, from now on:\n• %s", name, what, strings.Join(added, "\n• ")),
		Run:    func(context.Context) error { return m.setSetting(id, key, value, at) }})
}

// addedPaths are the ones a new value of a list adds, as the question shows them, and where each
// leads.
func (m *Manager) addedPaths(s *Setting, id string, value any) (out []string, at []agreedPlace, err error) {
	home := m.opt.Home
	want, ok := PathValue(value)
	if value == nil {
		want = shownPaths(home, s.entries(home, nil))
	} else if !ok {
		return nil, nil, errors.New("it must be a list of paths")
	}
	var have []string
	for _, e := range s.entries(home, m.choices(id).settings[s.Key]) {
		full, _ := expandHome(home, e.Path)
		have = append(have, full)
	}
	at = []agreedPlace{}
	defaults := s.entries(home, nil)
	for _, p := range want {
		full, ok := expandHome(home, p)
		if !ok || !plainText(p) {
			return nil, nil, fmt.Errorf("%q must be a full path, or start with ~/", clip(cleanLine(p, 200), 80))
		}
		if slices.ContainsFunc(have, func(h string) bool { return samePath(h, full) }) {
			continue
		}
		line := tilde(home, full)
		var to agreedPlace
		if slices.ContainsFunc(defaults, func(e pathEntry) bool { f, _ := expandHome(home, e.Path); return samePath(f, full) }) {
			to, err = m.placeNow(full, s.Files)
		} else {
			var f userFolder
			f, err = m.checkUserPath(full, s.Files, s.Access == core.PathWrite)
			to = agreedPlace{Path: f.Path, Real: f.Real, ID: f.ID}
		}
		if err != nil {
			return nil, nil, err
		}
		if leads := leads(home, full, to.Real); leads != "" {
			line += ", which leads to " + leads
		}
		if to.Settings {
			line += ", where other programs keep their settings, which may hold passwords"
		}
		out, at = append(out, line), append(at, to)
	}
	return out, at, nil
}
