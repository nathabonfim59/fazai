package plugin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// Folders the user names while using a plugin ("show me the pictures in ~/Work/designs"). The
// plugin asks with fazai.allow, the user answers in the usual approval, and the plugin may read
// that folder, or also change what is in it, from then on.

// toolAllow asks the user about a folder. It is never listed, and a call is only known by the
// ticket apiAllow made for it, so neither the agent nor a plugin can use it by name.
const (
	toolAllow      = "plugin_folder"
	maxUserFolders = 100
)

// userFolder is a folder the user let a plugin read, or with Write also change.
type userFolder struct {
	Path string `json:"path"` // as named
	Real string `json:"real"` // where that led when the user agreed; if it changes, it no longer counts
	// ID is the folder itself, so another one put in its place doesn't count either. It is "" on disks
	// that number their files anew each time. For a single file it is the folder the file is in, since
	// programs save by replacing it.
	ID string `json:"id,omitempty"`
	// Write is missing in what older versions saved: those stay read-only.
	Write bool `json:"write,omitempty"`
}

// ticket is one question to the user that is under way.
type ticket struct {
	in      *instance
	folder  userFolder
	granted atomic.Bool
}

// privatePlaces are the folders of the environment where programs keep their sessions and keys.
func privatePlaces(environ []string) []string {
	var out []string
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "GNUPGHOME",
			"PASSWORD_STORE_DIR", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "SYSTEMROOT":
			if filepath.IsAbs(v) {
				out = append(out, filepath.Clean(v))
			}
		}
	}
	return out
}

// checkUserFolder decides whether the user may be asked about a folder at all. The name and the
// place it really leads to both have to pass.
func checkUserFolder(home string, private []string, path string) (userFolder, error) {
	return checkUserPath(home, private, path, false)
}

// checkUserPath is checkUserFolder, for a file with file.
func checkUserPath(home string, private []string, path string, file bool) (userFolder, error) {
	if !filepath.IsAbs(path) || !plainText(path) || len(path) > 1024 {
		return userFolder{}, errors.New("the path isn't valid")
	}
	if err := checkName(path); err != nil {
		return userFolder{}, err
	}
	path = filepath.Clean(path)
	// As far as there is something: an error must not tell whether a private file exists.
	real := realPath(path)
	why := offLimits(home, private, path, real)
	if why == "" {
		why = ownShare(real)
	}
	if why != "" {
		return userFolder{}, fmt.Errorf("%w: %s %s", errDenied, tilde(home, path), why)
	}
	if _, err := winsys.Resolve(path); err != nil {
		return userFolder{}, plainPathError(path, err)
	}
	switch info, err := os.Stat(real); {
	case !file && (err != nil || !info.IsDir()):
		return userFolder{}, fmt.Errorf("%s isn't a folder", path)
	case file && (err != nil || !info.Mode().IsRegular()):
		return userFolder{}, fmt.Errorf("%s isn't a file", path)
	}
	return userFolder{Path: path, Real: real, ID: placeID(real, file)}, nil
}

// ownShare says why a real path on the network is refused, or "". The names of this computer's
// private folders aren't known from out there.
func ownShare(real string) string {
	switch own, err := winsys.OwnShare(real); {
	case err != nil:
		return "is on the network, and fazai can't tell whether that is this computer"
	case own:
		return "is another name for a folder of this computer"
	}
	return ""
}

// offLimits says why no plugin gets the folder path, which leads to real, or "". The folders on the
// way to it are also compared by what they are: the home folder can be reached through a share, a
// second mount or another spelling, and then its private folders are still the same.
func offLimits(home string, private []string, path, real string) string {
	homes, places := []string{home, realPath(home)}, private
	for _, p := range private {
		places = append(places[:len(places):len(places)], realPath(p))
	}
	names := []string{path, real}
	chain := chainOf(real)
	if rel, ok := chain.from(home); ok {
		names = append(names, filepath.Join(home, rel))
	}
	for _, n := range names {
		if why := offLimitsName(runtime.GOOS, homes, places, n); why != "" {
			return why
		}
	}
	if chain.holds(home) {
		return whyBroad
	}
	if slices.ContainsFunc(private, chain.touches) {
		return whyOthers
	}
	return keyLimits(home, private, path, real, false)
}

func (in *instance) apiAllow(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	write := false
	switch mode, _ := textOf(c.Arg(1)); {
	case c.Arg(1) == nil, mode == "read":
	case mode == "write":
		write = true
	default:
		return nil, errors.New(`the second argument is "read" or "write"`)
	}
	if write {
		_, err = in.files.find(path, true)
	} else {
		_, err = in.files.stat(path)
	}
	if err == nil {
		return []lua.Value{true}, nil
	}
	if err := checkName(path); err != nil {
		return nil, in.callError(c, allowKind(err), err.Error())
	}
	full := in.files.expand(path)
	if offLimits(in.files.home, in.files.private, full, realPath(full)) == "" {
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			full = filepath.Dir(full) // a file stands for the folder it is in
		}
	}
	f, err := checkUserFolder(in.files.home, in.files.private, full)
	if err == nil {
		err = in.files.checkGrant(f.Path, f.Real)
	}
	if f.Write = write; err == nil && write {
		err = in.files.checkTarget(f.Real)
	}
	if err != nil {
		return nil, in.callError(c, allowKind(err), err.Error())
	}
	others := 0
	for _, g := range in.files.now.Load().grants {
		if g.from == fromUser && !samePath(g.path, f.Path) {
			others++
		}
	}
	if others >= maxUserFolders {
		return nil, in.callError(c, kindFailed, fmt.Sprintf("the user already allowed %d folders", maxUserFolders))
	}
	in.calling.Store(true)
	defer in.calling.Store(false)
	res, granted, err := in.host.allow(c.Context(), in, f)
	if err != nil {
		in.noteKill(err)
		return nil, err
	}
	if granted {
		return []lua.Value{true}, nil
	}
	if callKind(res) == kindRefused {
		return []lua.Value{false, kindRefused}, nil
	}
	return nil, in.callError(c, callKind(res), resultLines(res))
}

// allowKind is the kind of error for a folder the user isn't even asked about.
func allowKind(err error) string {
	switch {
	case errors.Is(err, errDenied):
		return kindOffLimits
	case errors.Is(err, fs.ErrNotExist):
		return kindMissing
	}
	return kindFailed
}

// allow asks the user through the controller, as a nested tool call.
func (m *Manager) allow(ctx context.Context, in *instance, f userFolder) (mcp.CallResult, bool, error) {
	t := &ticket{in: in, folder: f}
	key := rand.Text()
	m.mu.Lock()
	m.tickets[key] = t
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.tickets, key)
		m.mu.Unlock()
	}()
	args, err := json.Marshal(map[string]string{"ticket": key})
	if err != nil {
		return mcp.CallResult{}, false, err
	}
	res, err := tools.Invoke(ctx, toolAllow, args)
	return res, t.granted.Load(), err
}

func (m *Manager) prepareAllow(raw json.RawMessage) (tools.Prepared, bool, error) {
	var args struct {
		Ticket string `json:"ticket"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return tools.Prepared{}, false, nil
	}
	m.mu.Lock()
	t := m.tickets[args.Ticket]
	delete(m.tickets, args.Ticket) // good for one call
	m.mu.Unlock()
	if t == nil {
		return tools.Prepared{}, false, nil
	}
	name := cleanLine(t.in.b.manifest.Name, 60)
	title, what := "Letting "+name+" read a folder", "read"
	if t.folder.Write {
		title, what = "Letting "+name+" change a folder", "read AND CHANGE the files in"
	}
	detail := fmt.Sprintf("Let %s %s %s, from now on", name, what, tilde(m.opt.Home, t.folder.Path))
	detail += leadsTo(m.opt.Home, t.folder.Path, t.folder.Real)
	if t.folder.Write {
		detail += "\nIt can add, overwrite and delete any file in it and in the folders inside it."
	} else {
		detail += "\nThat is every file in it and in the folders inside it. It can't change them."
	}
	return tools.Prepared{
		Step:    core.Step{Tool: toolAllow, Title: title, Detail: detail},
		Mutates: true, MandatoryApproval: true,
		Prose:     true,
		AlwaysAsk: true, // yolo is about what a request does now, not about lasting access
		Run: func(ctx context.Context) (mcp.CallResult, error) {
			if err := ctx.Err(); err != nil {
				return mcp.CallResult{}, err
			}
			if err := m.grant(t); err != nil {
				return textResult(err.Error(), true), nil
			}
			t.granted.Store(true)
			return textResult("Allowed.", false), nil
		},
	}, true, nil
}

// grant remembers a folder the user just agreed to. It doesn't wait for other changes to plugins:
// one of them may be waiting for the call that asked.
func (m *Manager) grant(t *ticket) error {
	now, err := checkUserFolder(m.opt.Home, m.private, t.folder.Path)
	if err != nil {
		return err
	}
	if now.Path != t.folder.Path || now.Real != t.folder.Real || now.ID != t.folder.ID {
		return errors.New("the folder changed while the user was asked")
	}
	id := t.in.id
	return m.disk.locked(m.ctx, func() error {
		st, err := m.disk.load()
		if err != nil {
			return err
		}
		if t.in.ctx.Err() != nil {
			return errStopped
		}
		if err := m.turnOnFolder(st, id, t.in.b.manifest, t.folder.Path, t.folder.Write, &agreedPlace{Real: t.folder.Real, ID: t.folder.ID}, func() (userFolder, error) { return t.folder, nil }); err != nil {
			return err
		}
		if err := m.disk.save(st); err != nil {
			return err
		}
		m.apply(st, id)
		return nil
	})
}
