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
	// Write is missing in what older versions saved: those stay read-only.
	Write bool `json:"write,omitempty"`
}

// ticket is one question to the user that is under way.
type ticket struct {
	in      *instance
	folder  userFolder
	granted atomic.Bool
}

// tilde shortens a path in the home folder for people.
func tilde(home, path string) string {
	if home != "" && path != home && inside(home, path) {
		return "~" + path[len(home):]
	}
	return path
}

// systemPlaces hold the system's files, not the user's.
var systemPlaces = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/nix", "/opt", "/proc", "/root", "/run", "/sbin",
	"/sys", "/usr", "/var", "/system", "/library", "/applications", "/private", "/cores", "/lost+found",
}

// sharedPlaces are too broad themselves; a folder in them is fine.
var sharedPlaces = []string{"/tmp", "/private/tmp", "/mnt", "/media", "/run/media", "/volumes", "/home", "/users"}

// secretNames keep keys, passwords and sessions, wherever they are.
var secretNames = []string{
	".ssh", ".gnupg", ".gpg", ".aws", ".azure", ".kube", ".docker", ".gcloud", ".oci", ".password-store", ".mozilla",
	".thunderbird", ".pki", ".vault-token", ".1password", ".bitwarden", "keyrings", "keychains", "kwalletd",
}

// privatePlaces are the folders of the environment where programs keep their sessions and keys.
func privatePlaces(environ []string) []string {
	var out []string
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "GNUPGHOME",
			"PASSWORD_STORE_DIR", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "SYSTEMROOT":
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
	if !filepath.IsAbs(path) || !plainText(path) || len(path) > 1024 {
		return userFolder{}, errors.New("the folder's path isn't valid")
	}
	path = filepath.Clean(path)
	// Before the disk is looked at: an error must not tell whether a private file exists.
	if why := offLimits(home, private, path); why != "" {
		return userFolder{}, fmt.Errorf("%w: %s %s", errDenied, path, why)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return userFolder{}, plainPathError(path, err)
	}
	if why := offLimits(home, private, real); why != "" {
		return userFolder{}, fmt.Errorf("%w: %s %s", errDenied, path, why)
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return userFolder{}, fmt.Errorf("%s isn't a folder", path)
	}
	return userFolder{Path: path, Real: real}, nil
}

// offLimits says why no plugin gets dir, or "". Upper case never matters here: some disks ignore it.
func offLimits(home string, private []string, dir string) string {
	low := strings.ToLower
	d := low(dir)
	within := func(p string) bool { return inside(low(p), d) }
	inHome := false
	for _, h := range []string{home, realPath(home)} {
		if inside(d, low(h)) {
			return "is too broad: name a folder inside it"
		}
		if !within(h) {
			continue
		}
		inHome = true
		first, _, _ := strings.Cut(strings.TrimPrefix(d[len(low(h)):], string(filepath.Separator)), string(filepath.Separator))
		if strings.HasPrefix(first, ".") || first == "snap" && runtime.GOOS == "linux" || first == "appdata" && runtime.GOOS == "windows" {
			return "is where programs keep settings, sessions and keys"
		}
		if first == "library" && runtime.GOOS == "darwin" && !within(filepath.Join(h, "Library", "Mobile Documents")) && !within(filepath.Join(h, "Library", "CloudStorage")) {
			return "is where programs keep settings, sessions and keys"
		}
	}
	for _, p := range private {
		for _, p := range []string{p, realPath(p)} {
			if within(p) || inside(d, low(p)) {
				return "holds files of fazai or of other programs"
			}
		}
	}
	for _, part := range strings.Split(d, string(filepath.Separator)) {
		if slices.Contains(secretNames, part) {
			return "is where keys or passwords are kept"
		}
	}
	if d == filepath.Dir(d) || slices.Contains(sharedPlaces, d) {
		return "is too broad: name a folder inside it"
	}
	if inHome || within("/run/media") || within("/private/tmp") || within("/var/home") || within("/private/var/folders") {
		return ""
	}
	for _, p := range systemPlaces {
		if within(p) {
			return "belongs to the system"
		}
	}
	return ""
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
		_, _, err = in.files.find(path, true)
	} else {
		_, err = in.files.stat(path)
	}
	if err == nil {
		return []lua.Value{true}, nil
	}
	full := in.files.expand(path)
	if offLimits(in.files.home, in.files.private, full) == "" {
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
	others := slices.DeleteFunc(slices.Clone(in.files.folders), func(o userFolder) bool { return o.Path == f.Path })
	if len(others) >= maxUserFolders {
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
		in.files.folders = append(others, f)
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
	if t.folder.Real != t.folder.Path {
		detail += fmt.Sprintf("\nIt leads to %s", t.folder.Real)
	}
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

// grant remembers a folder the user just agreed to. The plugin is in the middle of a call, so
// unlike every other change this one must not restart it.
func (m *Manager) grant(t *ticket) error {
	now, err := checkUserFolder(m.opt.Home, m.private, t.folder.Path)
	if err != nil {
		return err
	}
	if now.Path != t.folder.Path || now.Real != t.folder.Real {
		return errors.New("the folder changed while the user was asked")
	}
	id := t.in.id
	var list []userFolder
	err = m.disk.locked(m.ctx, func() error {
		st, err := m.disk.load()
		if err != nil {
			return err
		}
		if t.in.ctx.Err() != nil {
			return errStopped
		}
		list = addFolder(st, id, t.folder)
		return m.disk.save(st)
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	if r := m.records[id]; r != nil && r.in == t.in {
		r.folders = list
	}
	m.mu.Unlock()
	m.publish()
	return nil
}

func addFolder(st *diskState, id string, f userFolder) []userFolder {
	list := slices.DeleteFunc(slices.Clone(st.Folders[id]), func(o userFolder) bool { return o.Path == f.Path })
	list = append(list, f)
	if st.Folders == nil {
		st.Folders = map[string][]userFolder{}
	}
	st.Folders[id] = list
	return list
}

// SetFolder lets a plugin read a folder, with write also change it, or takes both back. path is
// absolute.
func (m *Manager) SetFolder(id, path string, on, write bool) error {
	path = filepath.Clean(path)
	var f userFolder
	if on {
		var err error
		if f, err = checkUserFolder(m.opt.Home, m.private, path); err != nil {
			return err
		}
		if f.Write = write; write {
			a := &fileAccess{programs: programFolders(m.opt.Environ(), m.opt.Home), links: m.linkFolders}
			if err := a.checkTarget(f.Real); err != nil {
				return err
			}
		}
	}
	return m.change(id, func(st *diskState) error {
		if !m.isBuiltIn(id) {
			if _, err := m.entry(st, id); err != nil {
				return err
			}
		}
		if on {
			if len(st.Folders[id]) >= maxUserFolders && !slices.ContainsFunc(st.Folders[id], func(o userFolder) bool { return o.Path == f.Path }) {
				return fmt.Errorf("it already has %d folders", maxUserFolders)
			}
			addFolder(st, id, f)
			return nil
		}
		left := slices.DeleteFunc(slices.Clone(st.Folders[id]), func(o userFolder) bool { return o.Path == path || o.Real == path })
		if len(left) == len(st.Folders[id]) {
			return fmt.Errorf("%s isn't one of the folders you allowed", path)
		}
		if st.Folders[id] = left; len(left) == 0 {
			delete(st.Folders, id)
		}
		return nil
	})
}

func folderSentences(home string, list []userFolder) []string {
	var out []string
	for _, f := range list {
		what := "Read files in "
		if f.Write {
			what = "Read, change and delete files in "
		}
		out = append(out, what+tilde(home, f.Path)+", which you allowed")
	}
	return out
}
