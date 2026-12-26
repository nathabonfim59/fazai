package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nathabonfim59/fazai/internal/config"
)

const (
	stateFile     = "plugins.json"
	lockFile      = ".lock"
	maxStateSize  = 4 << 20
	maxStore      = 1 << 20
	maxSecret     = 64 << 10
	maxSecretFile = 8 << 20
	lockWait      = 10 * time.Second
	stateVersion  = 1
)

// disk is the plugin folder, StateDir/plugins:
//
//	plugins.json     what is on, and what the user agreed to
//	agreed.json      its copy as fazai last wrote it (outside.go)
//	installed/<id>   the files of a plugin
//	data/<id>        what the plugin writes
//	store/<id>.json  fazai.store
//	secrets/<id>.json
//	builtin/<id>     the files of the plugins inside fazai, for fazai.plugin_dir
//	tmp              plugins being installed
//
// Changes are made with the lock file held, after reading plugins.json again, so the daemon and
// the command line can both make them.
type disk struct {
	dir     config.PrivateDir
	daemon  *atomic.Bool // set while this process is the running fazai
	outside func(held)   // told when plugins.json gives more than agreed to
}

// diskState is plugins.json.
type diskState struct {
	Version    int                   `json:"version"`
	BuiltInOff []string              `json:"builtin_off,omitempty"`
	Plugins    map[string]*diskEntry `json:"plugins"`
	// NeverKept is only in the copy: the plugins that wait for the user's answer because there was no
	// copy, not because something changed plugins.json.
	NeverKept []string `json:"never_kept,omitempty"`
	// Folders are those the user let each plugin read, the ones that come with fazai included.
	Folders map[string][]userFolder `json:"folders,omitempty"`
	// FoldersOff are those the user switched off, as full paths. They stay when a new version
	// doesn't ask for them any more: what is in one stays out of reach as well.
	FoldersOff map[string][]string `json:"folders_off,omitempty"`
	// Places is where the folders of plugin.json, and the defaults of settings, led when the user
	// agreed to them. Without one there is no access.
	Places map[string][]agreedPlace `json:"places,omitempty"`
	// Settings are the values the user chose, by plugin and key. A list of paths is a []pathEntry.
	Settings map[string]map[string]json.RawMessage `json:"settings,omitempty"`
}

// diskEntry is one installed plugin.
type diskEntry struct {
	Enabled bool     `json:"enabled"`
	Granted []string `json:"granted,omitempty"` // Permissions.keys at the time the user agreed
	Hash    string   `json:"hash,omitempty"`    // of the files the user agreed to run
	Link    string   `json:"link,omitempty"`    // a folder under development, used in place
}

func (d disk) sub(elem ...string) string {
	return filepath.Join(append([]string{d.dir.Path()}, elem...)...)
}
func (d disk) installed(id string) string { return d.sub("installed", id) }
func (d disk) data(id string) string      { return d.sub("data", id) }

// load reads plugins.json, without what something else than fazai added to it.
func (d disk) load() (*diskState, error) {
	h, err := d.compare()
	if err != nil {
		return nil, err
	}
	if len(h.more) > 0 && d.outside != nil {
		d.outside(h)
	}
	return h.st, nil
}

// compare holds plugins.json against its copy. A file that is gone is a change like any other.
func (d disk) compare() (held, error) {
	found, err := d.read(stateFile)
	if err != nil {
		return held{}, err
	}
	if found == nil {
		found = &diskState{Version: stateVersion, Plugins: map[string]*diskEntry{}}
	}
	found.NeverKept = nil // only the copy says this
	agreed, err := d.read(agreedFile)
	if err != nil && !errors.Is(err, errDamaged) {
		return held{}, err
	}
	h := held{found: found}
	if agreed == nil {
		h.st, h.more = guard(found, bare(found))
		h.never = h.more
		return h, nil
	}
	h.st, h.more = guard(found, agreed)
	h.never = slices.DeleteFunc(slices.Clone(agreed.NeverKept), func(id string) bool { return !slices.Contains(h.more, id) })
	return h, nil
}

// errDamaged marks a file of ours that was read and makes no sense.
var errDamaged = errors.New("damaged")

func (d disk) parse(name string, data []byte) (*diskState, error) {
	st := &diskState{Version: stateVersion, Plugins: map[string]*diskEntry{}}
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("%s is damaged (%v); delete it to start over with every plugin off%w", d.sub(name), jsonError(data, err), hidden{errDamaged})
	}
	if st.Version != stateVersion {
		return nil, fmt.Errorf("%s was written by another version of fazai%w", d.sub(name), hidden{errDamaged})
	}
	if st.Plugins == nil {
		st.Plugins = map[string]*diskEntry{}
	}
	for id, e := range st.Plugins {
		if CheckID(id) != nil || e == nil {
			delete(st.Plugins, id)
		}
	}
	return st, nil
}

// save writes the state and its copy. What the user has yet to answer stays in plugins.json, except
// whether the plugins in decided are on: that they said now. The copy goes first: cut short in
// between, plugins.json gives too little or is asked about, never too much.
func (d disk) save(st *diskState, decided ...string) error { return d.settle(st, decided, nil) }

// settle is save, with nothing left to answer about the plugins in done.
func (d disk) settle(st *diskState, decided, done []string) error {
	h, err := d.compare()
	if err != nil {
		return err
	}
	file := h.keep(st, decided, done)
	_, more := guard(file, st)
	if err := d.write(agreedFile, st.marked(h, more)); err != nil {
		return err
	}
	return d.write(stateFile, file)
}

func (d disk) write(name string, st *diskState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return d.dir.Write(name, "plugins", append(data, '\n'))
}

// open opens a lock file.
func (d disk) open(name string) (*os.File, error) {
	dir, err := d.dir.Ensure("plugins")
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	// macOS can say that the file doesn't exist while another fazai is creating it.
	for range 5 {
		if !errors.Is(err, fs.ErrNotExist) {
			break
		}
		time.Sleep(5 * time.Millisecond)
		f, err = root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("plugin lock: %w", err)
	}
	return f, nil
}

// locked runs fn with the lock file held.
func (d disk) locked(ctx context.Context, fn func() error) (err error) {
	if !d.daemon.Load() {
		if err := d.free(); err != nil {
			return err
		}
	}
	f, err := d.open(lockFile)
	if err != nil {
		return err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	for {
		ok, err := tryLock(f)
		if err != nil {
			return fmt.Errorf("plugin lock: %w", err)
		}
		if ok {
			break
		}
		if sleep(ctx, 50*time.Millisecond) != nil {
			return errors.New("another fazai command is changing the plugins; try again")
		}
	}
	defer unlock(f)
	return fn()
}

// recover cleans up after an install that was cut short, with the lock held. The old version of
// a plugin whose replacement never arrived goes back in place.
func (d disk) recover() {
	entries, err := os.ReadDir(d.sub("tmp"))
	if err != nil {
		return
	}
	for _, e := range entries {
		path := d.sub("tmp", e.Name())
		if rest, ok := strings.CutPrefix(e.Name(), "old-"); ok {
			if i := strings.LastIndexByte(rest, '-'); i > 0 && CheckID(rest[:i]) == nil {
				if _, err := os.Lstat(d.installed(rest[:i])); errors.Is(err, fs.ErrNotExist) {
					if os.Rename(path, d.installed(rest[:i])) == nil {
						continue
					}
				}
			}
		}
		_ = os.RemoveAll(path)
	}
}

func (d disk) tmp(kind, id string) (string, error) {
	dir, err := d.dir.Sub("tmp").Ensure("plugins")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, kind+"-"+id+"-"+rand.Text()), nil
}

// put replaces the files of a plugin in one step and then runs commit, with the lock held. When
// anything fails the old files are back.
func (d disk) put(b *bundle, commit func() error) error {
	id := b.manifest.ID
	fresh, err := d.tmp("new", id)
	if err != nil {
		return err
	}
	defer os.RemoveAll(fresh)
	if err := writeTree(fresh, b.files); err != nil {
		return fmt.Errorf("can't save the plugin: %w", err)
	}
	if _, err := d.dir.Sub("installed").Ensure("plugins"); err != nil {
		return err
	}
	old, err := d.setAside(id)
	if err != nil {
		return err
	}
	if err = os.Rename(fresh, d.installed(id)); err == nil {
		if err = commit(); err == nil {
			if old != "" {
				_ = os.RemoveAll(old) // recover removes what stays
			}
			return nil
		}
		err = errors.Join(err, os.RemoveAll(d.installed(id)))
	}
	if old != "" {
		err = errors.Join(err, os.Rename(old, d.installed(id)))
	}
	return fmt.Errorf("can't install the plugin: %w", err)
}

// setAside moves the installed files of id out of the way. "" when there are none.
func (d disk) setAside(id string) (string, error) {
	old, err := d.tmp("old", id)
	if err != nil {
		return "", err
	}
	switch err := os.Rename(d.installed(id), old); {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("can't replace the plugin: %w", err)
	}
	return old, nil
}

// writeTree writes checked files into a new folder.
func writeTree(dir string, files map[string][]byte) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, data := range files {
		p := filepath.FromSlash(name)
		if err := root.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// source reads the files of an installed or linked plugin.
func (d disk) source(id string, e *diskEntry) (*bundle, error) {
	dir := d.installed(id)
	if e.Link != "" {
		dir = e.Link
	}
	files, err := readFolder(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("its folder %s is gone", dir)
	}
	if err != nil {
		return nil, err
	}
	b, err := newBundle(files, false)
	if err != nil {
		return nil, err
	}
	if b.manifest.ID != id {
		return nil, fmt.Errorf("its plugin.json now has the id %q", b.manifest.ID)
	}
	return b, nil
}

func (d disk) secrets(id string) (map[string]string, error) {
	m := map[string]string{}
	data, err := d.dir.Sub("secrets").Read(id+".json", maxSecretFile)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, fmt.Errorf("can't read the plugin's secrets: %w", err)
	}
	if json.Unmarshal(data, &m) != nil {
		return nil, errors.New("the file with the plugin's secrets is damaged; set them again after removing it")
	}
	return m, nil
}

// setSecret stores a value, or forgets it with "". Call it with the lock held.
func (d disk) setSecret(id, name, value string) error {
	m, err := d.secrets(id)
	if err != nil {
		return err
	}
	if value == "" {
		delete(m, name)
	} else {
		m[name] = value
	}
	if len(m) == 0 {
		return d.dir.Sub("secrets").Remove(id+".json", "the plugin's secrets")
	}
	data, err := json.Marshal(m)
	if err != nil {
		return errors.New("can't store the secret")
	}
	return d.dir.Sub("secrets").Write(id+".json", "secrets", data)
}

// kvStore is fazai.store. The holder of the plugin's lock uses it.
type kvStore struct {
	dir   config.PrivateDir
	name  string
	mem   bool // never written
	data  map[string]json.RawMessage
	size  int
	dirty bool
}

func openStore(dir config.PrivateDir, id string) (*kvStore, error) {
	s := &kvStore{dir: dir, name: id + ".json", data: map[string]json.RawMessage{}}
	data, err := dir.Read(s.name, 2*maxStore)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("can't read the plugin's stored values: %w", err)
	}
	if err := json.Unmarshal(data, &s.data); err != nil || s.data == nil {
		return nil, fmt.Errorf("the plugin's stored values are damaged: %s", filepath.Join(dir.Path(), s.name))
	}
	for k, v := range s.data {
		s.size += len(k) + len(v)
	}
	return s, nil
}

func (s *kvStore) get(key string) (json.RawMessage, bool) {
	v, ok := s.data[key]
	return v, ok
}

func (s *kvStore) set(key string, v json.RawMessage) error {
	if key == "" || len(key) > 256 || !plainText(key) {
		return errors.New("the key must be 1 to 256 characters of text")
	}
	old, had := s.data[key]
	if v == nil && !had || had && bytes.Equal(old, v) {
		return nil
	}
	size := s.size
	if had {
		size -= len(key) + len(old)
	}
	if v != nil {
		size += len(key) + len(v)
	}
	if size > maxStore && size > s.size {
		return fmt.Errorf("the stored values would be larger than %d MB in all", maxStore>>20)
	}
	if v == nil {
		delete(s.data, key)
	} else {
		s.data[key] = v
	}
	s.size, s.dirty = size, true
	return nil
}

func (s *kvStore) keys() []string {
	out := make([]string, 0, len(s.data))
	for k := range s.data {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *kvStore) flush() error {
	if !s.dirty || s.mem {
		return nil
	}
	data, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	if err := s.dir.Write(s.name, "store", data); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

func without(list []string, s string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == s })
}
