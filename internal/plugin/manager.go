// Package plugin runs fazai's plugins: folders with a plugin.json and Lua code that add tools,
// phrases and screens. docs/plugins-api.md is the specification.
//
// Every plugin has its own Lua state, lock and goroutines, and reaches the outside only through
// the functions in host.go, which check its permissions each time. The plugins that come with
// fazai go through the same code: being built in only means on by default, not removable or
// replaceable, first when two plugins have the same phrase, and allowed to use "native".
//
// The controller asks for tools, phrases and guidance with its lock held. Those answers come from
// a snapshot, so no plugin can hold it up.
package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nathabonfim59/fazai/internal/config"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// Options configure a Manager.
type Options struct {
	// StateDir is fazai's state folder; plugins live in its "plugins" folder. "" is the default.
	StateDir string
	// ConfigDir is fazai's settings folder, which no plugin may touch. "" is the default.
	ConfigDir string
	// Home is the user's home folder; "" asks the system.
	Home string
	// BuiltIn has one folder per plugin that comes with fazai (plugins.FS).
	BuiltIn fs.FS
	// Stage draws views; nil makes fazai.show fail. The Manager takes its view events.
	Stage core.Stage
	// Notify shows a line in the capsule. It may lock the controller.
	Notify func(string)
	// Ask submits a request as if the user had said it, when nothing else is running, and says
	// whether it did. It may lock the controller. nil never starts one.
	Ask func(text string) bool
	// AllowHTML says whether the user turned on Settings.AllowHTML; nil is no. It may lock the
	// controller.
	AllowHTML func() bool
	// Logger is slog.Default() when nil.
	Logger *slog.Logger
	// Environ is os.Environ when nil. Programs get an allowlisted part of it.
	Environ func() []string
	// RunProcess starts programs; tools.RunProcess when nil.
	RunProcess func(context.Context, tools.Cmd) (tools.CmdResult, error)
	// Language is the language the user set for dictation, "" for none; nil is none. It may lock
	// the controller.
	Language func() string
	// Outside is told in a goroutine of its own when plugins.json gives plugins more than the user
	// agreed to. Nothing of that counts until the change it is given has run.
	Outside func(Outside)
	// Network replaces DNS, dialing and TLS roots in tests.
	Network Network

	only string // see fileAccess.only
}

// Manager installs and runs plugins. It implements orchestrator.Extensions and core.Plugins;
// Tools is its tools.Source. Without Start it only manages what is on disk, for the command line.
type Manager struct {
	opt      Options
	log      *slog.Logger
	disk     disk
	reserved map[string]bool            // names of fazai's own tools
	schemas  map[string]json.RawMessage // and the arguments of those of the registry
	browser  []string                   // the browser_* ones
	private  []string                   // folders fazai.allow never opens
	viewSeq  atomic.Uint64

	ctx    context.Context
	cancel context.CancelFunc

	opMu    sync.Mutex // one change at a time; held while a plugin loads
	started bool       // under opMu
	using   *os.File   // under opMu: the lock that tells the command line that fazai runs

	mu      sync.Mutex // guards what follows, briefly
	records map[string]*record
	tickets map[string]*ticket // questions of fazai.allow under way
	outside *diskState         // the last plugins.json with more in it than agreed to
	snap    atomic.Pointer[snapshot]

	htmlMu sync.Mutex  // one SettingsChanged at a time
	htmlOn atomic.Bool // pages can be shown, as of the last SettingsChanged

	turnMu  sync.Mutex
	request string
	reply   string
	inTurn  bool
}

// record is what is known about one plugin.
type record struct {
	id      string
	builtIn bool
	b       *bundle // nil when it can't be read
	entry   diskEntry
	enabled bool
	err     string // why it isn't running
	in      *instance
	listed  string         // hash of the files whose permissions List last showed
	places  *[]agreedPlace // and where their folders led; nil when that was no question
	you     choices
	loading *instance // being loaded; apply reaches it too
	missed  []string  // settings changed meanwhile
	home    string
	stamp   string // state of a linked folder's files when it was read
}

// snapshot answers the controller. It is replaced as a whole and never changes.
type snapshot struct {
	tools      []mcp.Tool
	byName     map[string]toolRef
	phrases    []phraseRef // in order of precedence
	contexts   []*instance
	guidance   string
	browserOff bool
	infos      []core.PluginInfo
	sum        [sha256.Size]byte
	revision   uint64
}

type toolRef struct {
	in  *instance
	def *toolDef
}

type phraseRef struct {
	phraseMatch
	in *instance
}

var (
	_ tools.Source            = source{}
	_ orchestrator.Extensions = (*Manager)(nil)
	_ core.Plugins            = (*Manager)(nil)
)

// New prepares a Manager. Nothing is read or started yet.
func New(opt Options) (*Manager, error) {
	var err error
	if opt.StateDir == "" {
		if opt.StateDir, err = config.StateDir(); err != nil {
			return nil, err
		}
	}
	if opt.ConfigDir == "" {
		if opt.ConfigDir, err = config.ConfigDir(); err != nil {
			return nil, err
		}
	}
	if opt.Home == "" {
		if opt.Home, err = os.UserHomeDir(); err != nil {
			return nil, fmt.Errorf("plugins: %w", err)
		}
	}
	if !filepath.IsAbs(opt.Home) {
		return nil, fmt.Errorf("plugins: the home folder %q is not a full path", opt.Home)
	}
	opt.Home = filepath.Clean(opt.Home)
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	if opt.Environ == nil {
		opt.Environ = os.Environ
	}
	if opt.RunProcess == nil {
		opt.RunProcess = tools.RunProcess
	}
	dir, err := config.NewPrivateDir(opt.StateDir, "plugins")
	if err != nil {
		return nil, err
	}
	reg, err := tools.New(tools.Dependencies{})
	if err != nil {
		return nil, err
	}
	m := &Manager{opt: opt, log: opt.Logger, schemas: map[string]json.RawMessage{}, disk: disk{dir: dir, daemon: new(atomic.Bool)}, reserved: map[string]bool{toolAllow: true}, records: map[string]*record{},
		tickets: map[string]*ticket{}, private: append(privatePlaces(opt.Environ()), opt.StateDir, opt.ConfigDir)}
	m.disk.outside = m.noteOutside
	for _, t := range reg.List() {
		m.reserved[t.Name], m.schemas[t.Name] = true, t.InputSchema
		if strings.HasPrefix(t.Name, "browser_") {
			m.browser = append(m.browser, t.Name)
		}
	}
	for _, t := range agentTools() {
		m.reserved[t.Name] = true
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.publish()
	return m, nil
}

// Start reads the plugins and loads the ones that are on, all at the same time. It returns when
// they are ready, or after a short while with the slow ones still loading. An error is about the
// plugin folder as a whole; a plugin that fails has its reason in List.
func (m *Manager) Start(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.started {
		return errors.New("plugins: already started")
	}
	m.started = true
	if m.opt.Stage != nil {
		m.opt.Stage.SetViewEvents(m.viewEvent)
	}
	m.SettingsChanged()
	var err error
	if m.using, err = m.disk.occupy(); err != nil {
		m.log.Warn("plugins", "err", err)
	}
	m.disk.daemon.Store(true)
	err = m.disk.locked(ctx, func() error { m.disk.recover(); return errors.Join(m.disk.settle(), m.agreeBuiltIns()) })
	if serr := m.scan(); err == nil {
		err = serr
	}
	m.mu.Lock()
	recs := make([]*record, 0, len(m.records))
	for _, r := range m.records {
		recs = append(recs, r)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, r := range recs {
		wg.Go(func() { m.launch(r) })
	}
	ready := make(chan struct{})
	go func() { wg.Wait(); close(ready) }()
	t := time.NewTimer(time.Second)
	defer t.Stop()
	select {
	case <-ready:
	case <-t.C:
	case <-ctx.Done():
	}
	go m.watchLinks()
	return err
}

// Close stops every plugin.
func (m *Manager) Close() error {
	m.cancel()
	if m.opt.Stage != nil {
		m.opt.Stage.SetViewEvents(nil)
	}
	m.mu.Lock()
	var running []*instance
	for _, r := range m.records {
		if r.in != nil {
			running = append(running, r.in)
			r.in = nil
		}
	}
	m.mu.Unlock()
	m.publish()
	var wg sync.WaitGroup
	for _, in := range running {
		wg.Go(in.stop)
	}
	wg.Wait()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.using != nil {
		m.using.Close()
		m.using = nil
	}
	return nil
}

// scan reads every plugin from disk into records, keeping the running ones. Call it with opMu.
func (m *Manager) scan() error {
	st, err := m.disk.load()
	if err != nil {
		m.log.Error("plugins", "err", err)
		st = &diskState{Plugins: map[string]*diskEntry{}}
	}
	records := map[string]*record{}
	for _, id := range m.builtInIDs() {
		records[id] = m.readBuiltIn(id, st)
	}
	ids := map[string]bool{}
	for id := range st.Plugins {
		ids[id] = true
	}
	if entries, derr := os.ReadDir(m.disk.sub("installed")); derr == nil {
		for _, e := range entries {
			if CheckID(e.Name()) == nil {
				ids[e.Name()] = true
			}
		}
	}
	for id := range ids {
		if records[id] != nil {
			m.log.Warn("an installed plugin has the id of one that comes with fazai; it is not used", "id", id)
			continue
		}
		records[id] = m.readInstalled(id, st.Plugins[id], st.choices(id))
	}
	m.mu.Lock()
	for id, r := range records {
		if old := m.records[id]; old != nil {
			r.in, r.listed, r.places = old.in, old.listed, old.places
		}
	}
	m.records = records
	m.mu.Unlock()
	m.publish()
	return err
}

func (m *Manager) builtInIDs() []string {
	if m.opt.BuiltIn == nil {
		return nil
	}
	entries, err := fs.ReadDir(m.opt.BuiltIn, ".")
	if err != nil {
		m.log.Error("built-in plugins", "err", err)
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && CheckID(e.Name()) == nil {
			ids = append(ids, e.Name())
		}
	}
	return ids
}

func (m *Manager) isBuiltIn(id string) bool { return slices.Contains(m.builtInIDs(), id) }

func (m *Manager) readBuiltIn(id string, st *diskState) *record {
	r := &record{id: id, builtIn: true, you: st.choices(id), home: m.opt.Home, enabled: !slices.Contains(st.BuiltInOff, id)}
	sub, err := fs.Sub(m.opt.BuiltIn, id)
	if err == nil {
		var files map[string][]byte
		if files, err = readFS(sub, nil); err == nil {
			r.b, err = newBundle(files, true)
		}
	}
	if err == nil && r.b.manifest.ID != id {
		err = fmt.Errorf("its plugin.json has the id %q", r.b.manifest.ID)
	}
	if err != nil {
		r.b, r.err = nil, err.Error()
		return r
	}
	// What the user agreed to by keeping it on is what fazai shipped.
	r.entry = diskEntry{Enabled: r.enabled, Hash: r.b.hash, Granted: r.b.manifest.keys()}
	return r
}

func (m *Manager) readInstalled(id string, e *diskEntry, you choices) *record {
	r := &record{id: id, you: you, home: m.opt.Home}
	if e != nil {
		r.entry = *e
		r.enabled = e.Enabled
	}
	if e == nil {
		e = &diskEntry{}
	}
	if e.Link != "" {
		r.stamp = folderStamp(e.Link)
	}
	b, err := m.disk.source(id, e)
	if err != nil {
		r.err = err.Error()
		return r
	}
	r.b = b
	if !m.started && r.enabled {
		if err := r.agreed(); err != nil {
			r.err = err.Error() // on the command line nothing else will say so
		}
	}
	return r
}

// agreed says why an enabled plugin may not run: it isn't what the user said yes to.
func (r *record) agreed() error {
	switch {
	case r.b == nil:
		return errors.New(r.err)
	case !covered(r.entry.Granted, r.b.manifest.keys()), !r.builtIn && needsMore(r.b.manifest, r.home, r.you):
		return errors.New("it asks for more than you agreed to; turn it on again to agree")
	case r.entry.Link == "" && r.entry.Hash != r.b.hash:
		return errors.New("its files changed since you turned it on; turn it on again if that was you")
	}
	return nil
}

// launch loads a plugin that is on. The caller has made sure nobody else launches the same one.
func (m *Manager) launch(r *record) {
	if !r.enabled || m.ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	err := r.agreed()
	m.mu.Unlock()
	var in *instance
	if err == nil {
		if in, err = m.newInstance(r.b, false); err == nil {
			m.mu.Lock()
			r.equip(in)
			r.loading, r.missed = in, nil
			m.mu.Unlock()
			if err = in.load(m.ctx); err != nil {
				err = errors.New(in.errText(err))
				in.stop()
			}
		}
	}
	m.mu.Lock()
	r.loading = nil
	missed := r.missed
	current := m.records[r.id] == r && m.ctx.Err() == nil
	switch {
	case !current:
	case err != nil:
		r.err = err.Error()
	default:
		r.err = ""
		r.in = in
	}
	m.mu.Unlock()
	switch {
	case err != nil:
		m.log.Warn("plugin not loaded", "plugin", r.id, "err", err)
	case !current:
		in.stop()
		return
	default:
		in.start()
		in.settingsChanged(missed)
	}
	m.publish()
}

// equip gives in the user's present choices. Call it with m.mu.
func (r *record) equip(in *instance) {
	mf := in.b.manifest
	in.files.now.Store(accessOf(mf, r.home, r.you, false))
	list := settingsOf(mf, r.home, r.you)
	in.settings.Store(&list)
}

// choices are the user's for a plugin that may not be there.
func (m *Manager) choices(id string) choices {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.records[id]; r != nil {
		return r.you
	}
	return choices{}
}

// newInstance builds a plugin's world. dry is for checking one: it gets an empty folder and no
// permission on files, secrets, or anything outside. It has no files and only the default settings
// until equip.
func (m *Manager) newInstance(b *bundle, dry bool) (*instance, error) {
	id := b.manifest.ID
	p := &b.manifest.Permissions
	in := &instance{
		id: id, b: b, dry: dry, log: m.log.With("plugin", id), codec: newCodec(),
		lock: make(chan struct{}, 1), events: make(chan event, maxQueued), handlers: map[string][]*lua.Function{},
		posts: pace{perSecond: 100, bytesPerSecond: 16 << 20}, shows: pace{perSecond: 30, bytesPerSecond: 16 << 20},
	}
	in.ctx, in.cancel = context.WithCancel(m.ctx)
	in.host = hostHooks{failed: func(in *instance, err error) { go m.failed(in, err) }}
	protected := []string{m.opt.StateDir, m.opt.ConfigDir}
	defaults := settingsOf(b.manifest, m.opt.Home, choices{})
	in.settings.Store(&defaults)
	if dry {
		tmp, err := os.MkdirTemp("", "fazai-plugin-")
		if err != nil {
			return nil, err
		}
		context.AfterFunc(in.ctx, func() { _ = os.RemoveAll(tmp) })
		in.log = slog.New(slog.DiscardHandler)
		in.files = newFileAccess(m.opt.Home, filepath.Join(tmp, "data"), filepath.Join(tmp, "plugin"), protected)
		in.kv = &kvStore{mem: true, data: map[string]json.RawMessage{}}
		in.secret = func(string) (string, bool, error) { return "", false, nil }
		if err := writeTree(in.files.pluginDir, b.files); err != nil {
			in.cancel()
			return nil, err
		}
	} else {
		data, err := m.disk.dir.Sub("data", id).Ensure("plugin data")
		if err != nil {
			return nil, err
		}
		dir, err := m.pluginFolder(b)
		if err != nil {
			return nil, err
		}
		in.files = newFileAccess(m.opt.Home, data, dir, protected)
		in.files.private = m.private
		in.files.programs = programFolders(m.opt.Environ(), m.opt.Home)
		in.files.links, in.files.only = m.linkFolders, m.opt.only
		in.files.made = func(g *grant, folder string) error { return m.made(id, g, folder) }
		if in.kv, err = openStore(m.disk.dir.Sub("store"), id); err != nil {
			return nil, err
		}
		in.secret = func(name string) (string, bool, error) {
			s, err := m.disk.secrets(id)
			v, ok := s[name]
			return v, ok, err
		}
		in.host.allow = m.allow
		in.host.opened = func() uint64 { return m.viewSeq.Add(1) }
		in.host.owner = func(tool string) string {
			if ref, ok := m.snap.Load().byName[tool]; ok {
				return ref.in.id
			}
			return ""
		}
		in.host.stage, in.host.notify, in.host.ask, in.host.changed = m.opt.Stage, m.opt.Notify, m.opt.Ask, m.publish
	}
	in.host.htmlOff, in.host.language = m.htmlOff, m.language
	if in.host.changed == nil {
		in.host.changed = func() {}
	}
	var hosts []hostRule
	for _, s := range p.HTTP {
		r, err := parseHostRule(s)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, r)
	}
	in.fetcher = newFetcher(hosts, m.opt.Network)
	in.runner = &runner{plugin: id, name: b.manifest.Name, files: in.files, environ: m.opt.Environ, run: m.opt.RunProcess}
	for _, s := range p.Commands {
		r, err := parseCommandRule(s)
		if err != nil {
			return nil, err
		}
		in.runner.rules = append(in.runner.rules, r)
	}
	return in, nil
}

// linkFolders are the folders of plugins that are used in place.
func (m *Manager) linkFolders() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, r := range m.records {
		if r.entry.Link != "" {
			out = append(out, r.entry.Link)
		}
	}
	return out
}

// language is the user's: the setting, else the system's, as "en" or "pt".
func (m *Manager) language() string {
	if m.opt.Language != nil {
		if l := shortLanguage(m.opt.Language()); l != "" {
			return l
		}
	}
	env := map[string]string{}
	for _, kv := range m.opt.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if env[k] != "" {
			if l := shortLanguage(env[k]); l != "" {
				return l
			}
			break
		}
	}
	return "en"
}

// shortLanguage is the "pt" of "pt-BR" and "pt_BR.UTF-8", or "" for what names no language.
func shortLanguage(s string) string {
	s = strings.ToLower(s)
	if i := strings.IndexFunc(s, func(r rune) bool { return r < 'a' || r > 'z' }); i >= 0 {
		s = s[:i]
	}
	if len(s) != 2 && len(s) != 3 {
		return ""
	}
	return s
}

// pluginFolder is where a plugin finds its own files. Those of a built-in one are unpacked, so
// that it works like any other. The code itself always runs from memory.
func (m *Manager) pluginFolder(b *bundle) (string, error) {
	id := b.manifest.ID
	m.mu.Lock()
	r := m.records[id]
	m.mu.Unlock()
	switch {
	case r != nil && r.entry.Link != "":
		return r.entry.Link, nil
	case r == nil || !r.builtIn:
		return m.disk.installed(id), nil
	}
	base, err := m.disk.dir.Sub("builtin").Ensure("plugins")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, id)
	if files, err := readFolder(dir); err == nil && hashFiles(files) == b.hash {
		return dir, nil
	}
	fresh, err := m.disk.tmp("new", id)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(fresh)
	if err := writeTree(fresh, b.files); err != nil {
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return dir, os.Rename(fresh, dir)
}

// failed takes a crashed or stuck plugin out of service.
func (m *Manager) failed(in *instance, err error) {
	in.cancel()
	m.mu.Lock()
	for _, r := range m.records {
		if r.in == in {
			r.in, r.err = nil, err.Error()
		}
	}
	m.mu.Unlock()
	m.log.Error("plugin turned off", "plugin", in.id, "err", err)
	in.stop()
	m.publish()
}

// refresh reads one plugin again after a change on disk and restarts it. A call that this ends says
// why, with changed as what happened. Call it with opMu.
func (m *Manager) refresh(id, changed string) error {
	st, err := m.disk.load()
	if err != nil {
		return err
	}
	var r *record
	switch {
	case m.isBuiltIn(id):
		r = m.readBuiltIn(id, st)
	case st.Plugins[id] != nil:
		r = m.readInstalled(id, st.Plugins[id], st.choices(id))
	}
	m.mu.Lock()
	var old *instance
	if o := m.records[id]; o != nil {
		old, o.in = o.in, nil
		if r != nil {
			r.listed, r.places = o.listed, o.places
		}
	}
	if r == nil {
		delete(m.records, id)
	} else {
		m.records[id] = r
	}
	m.mu.Unlock()
	if old != nil {
		if r != nil && r.enabled {
			old.stopWhy.Store(&stopError{changed + " changed meanwhile, so it was loaded again; try again"})
		}
		old.stop()
	}
	if r != nil && m.started {
		m.launch(r)
	}
	m.publish()
	return nil
}

// publish builds a new snapshot from the records.
func (m *Manager) publish() {
	m.mu.Lock()
	defer m.mu.Unlock()
	recs := make([]*record, 0, len(m.records))
	for _, r := range m.records {
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].builtIn != recs[j].builtIn {
			return recs[i].builtIn
		}
		return recs[i].id < recs[j].id
	})
	s := &snapshot{byName: map[string]toolRef{}, tools: agentTools()}
	var guidance strings.Builder
	var inView []phraseRef
	for _, r := range recs {
		info := r.info()
		if r.b != nil && r.b.manifest.Native == nativeBrowser {
			info.Tools = append(info.Tools, m.browser...)
			s.browserOff = !r.enabled
		}
		if in := r.in; in != nil {
			for _, d := range in.tools {
				if d.needsHTML && !m.htmlOn.Load() {
					continue
				}
				if _, taken := s.byName[d.full]; taken || m.reserved[d.full] {
					info.Error = fmt.Sprintf("another plugin or fazai itself already has a tool called %s, so that one is left out", d.full)
					continue
				}
				s.byName[d.full] = toolRef{in, d}
				s.tools = append(s.tools, d.descriptor())
				info.Tools = append(info.Tools, d.full)
			}
			if p := in.matches.Load(); p != nil {
				for _, pm := range *p {
					info.Phrases = append(info.Phrases, pm.src)
					if pm.def.view {
						inView = append(inView, phraseRef{pm, in})
					} else {
						s.phrases = append(s.phrases, phraseRef{pm, in})
					}
				}
			}
			if in.context != nil {
				s.contexts = append(s.contexts, in)
			}
			if in.guidance != "" {
				fmt.Fprintf(&guidance, "## %s plugin\n%s\n\n", cleanLine(r.b.manifest.Name, 60), in.guidance)
			}
		}
		s.infos = append(s.infos, info)
	}
	s.phrases = append(inView, s.phrases...)
	s.guidance = strings.TrimSpace(guidance.String())
	sum, err := json.Marshal([]any{s.tools, s.guidance, s.browserOff})
	if err != nil {
		m.log.Error("plugins", "err", err) // schemas are fazai's own JSON: can't happen
	}
	s.sum = sha256.Sum256(sum)
	s.revision = 1
	if old := m.snap.Load(); old != nil {
		s.revision = old.revision
		if old.sum != s.sum {
			s.revision++
		}
	}
	m.snap.Store(s)
}

func (r *record) info() core.PluginInfo {
	info := core.PluginInfo{ID: r.id, Name: r.id, BuiltIn: r.builtIn, Enabled: r.enabled, Error: r.err}
	if r.b != nil {
		mf := r.b.manifest
		info.Name, info.Version, info.Description, info.Author = mf.Name, mf.Version, mf.Description, mf.Author
		// Before it is on, this is what turning it on allows; afterwards what it may do.
		info.Permissions = sentences(mf, r.home, r.you, !r.enabled || r.agreed() != nil)
		info.Settings = settingsOf(mf, r.home, r.you)
		info.Folders = accessOf(mf, r.home, r.you, false).folderList()
		info.TakesFolders = takesFolders(mf, r.you)
	}
	return info
}

func cloneInfo(i core.PluginInfo) core.PluginInfo {
	i.Permissions, i.Tools, i.Phrases = slices.Clone(i.Permissions), slices.Clone(i.Tools), slices.Clone(i.Phrases)
	i.Settings, i.Folders = cloneSettings(i.Settings), slices.Clone(i.Folders)
	return i
}

// Tools returns the plugins' tools as a tools.Source: core.Plugins needs the name List too.
func (m *Manager) Tools() tools.Source { return source{m} }

type source struct{ m *Manager }

func (s source) List() []mcp.Tool { return slices.Clone(s.m.snap.Load().tools) }

func (s source) Hidden(name string) bool {
	return s.m.snap.Load().browserOff && slices.Contains(s.m.browser, name)
}

func (s source) Prepare(ctx context.Context, name string, args json.RawMessage) (p tools.Prepared, ok bool, err error) {
	defer func() {
		if e := recover(); e != nil {
			s.m.log.Error("plugin tool crashed", "tool", name, "panic", fmt.Sprint(e), "stack", string(debug.Stack()))
			p, ok, err = tools.Prepared{}, true, fmt.Errorf("%s crashed", name)
		}
	}()
	if name == toolAllow {
		return s.m.prepareAllow(args)
	}
	if p, ok, err := s.m.prepareAgentTool(ctx, name, args); ok {
		return p, true, err
	}
	ref, ok := s.m.snap.Load().byName[name]
	if !ok {
		return tools.Prepared{}, false, nil
	}
	p, err = ref.in.prepareTool(ctx, ref.def, args)
	return p, true, err
}

// Match implements orchestrator.Extensions.
func (m *Manager) Match(text string) (act orchestrator.LocalAction, matched bool) {
	defer func() {
		if e := recover(); e != nil {
			m.log.Error("plugin phrases", "panic", fmt.Sprint(e), "stack", string(debug.Stack()))
			act, matched = orchestrator.LocalAction{}, false
		}
	}()
	words, err := requestWords(text)
	if err != nil {
		return orchestrator.LocalAction{}, false
	}
	var p phraseRef
	var captures map[string]string
	var best uint64
	for _, q := range m.snap.Load().phrases { // those for views come first
		if matched && !q.def.view {
			break
		}
		seq := q.in.viewSeq.Load()
		if q.def.view && (!q.in.viewOpen.Load() || matched && seq <= best) {
			continue
		}
		if c, ok := q.match(text, words); ok {
			p, captures, best, matched = q, c, seq, true
			if !q.def.view {
				break
			}
		}
	}
	if matched {
		return orchestrator.LocalAction{
			Title: fmt.Sprintf("the %q phrase of %s", p.src, p.in.b.manifest.Name),
			Run: func(ctx context.Context) (orchestrator.LocalResult, error) {
				return p.in.runPhrase(ctx, p.def, captures, text)
			},
		}, true
	}
	return orchestrator.LocalAction{}, false
}

// TurnContext implements orchestrator.Extensions. The plugins are asked at the same time, so the
// slowest one decides how long it takes, at most contextTimeout.
func (m *Manager) TurnContext(ctx context.Context, text string) string {
	list := m.snap.Load().contexts
	if len(list) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, contextTimeout)
	defer cancel()
	type part struct {
		i    int
		text string
	}
	ch := make(chan part, len(list))
	for i, in := range list {
		go func() { ch <- part{i, in.turnContext(ctx, text)} }()
	}
	parts := make([]string, len(list))
wait:
	for range list {
		select {
		case p := <-ch:
			parts[p.i] = p.text
		case <-ctx.Done():
			break wait
		}
	}
	var b strings.Builder
	for i, p := range parts {
		if p != "" {
			fmt.Fprintf(&b, "[From the %s plugin]\n%s\n\n", cleanLine(list[i].b.manifest.Name, 60), p)
		}
	}
	return strings.TrimSpace(b.String())
}

// Guidance implements orchestrator.Extensions.
func (m *Manager) Guidance() string { return m.snap.Load().guidance }

// Revision implements orchestrator.Extensions.
func (m *Manager) Revision() uint64 { return m.snap.Load().revision }

// HandleEvent passes the controller's events on to the plugins. It never waits.
func (m *Manager) HandleEvent(ev core.Event) {
	if ev.Kind == core.EvSettings {
		go m.SettingsChanged() // the hook may lock the controller, and so may our caller
		return
	}
	m.turnMu.Lock()
	defer m.turnMu.Unlock()
	switch ev.Kind {
	case core.EvUserMessage:
		m.request, m.reply, m.inTurn = ev.Text, "", true
		m.broadcast("turn_started", map[string]any{"request": m.request})
	case core.EvAssistantMessage:
		m.reply = ev.Text
	case core.EvStepFinished:
		if ev.Step != nil {
			m.broadcast("step_done", map[string]any{
				"tool": ev.Step.Tool, "title": ev.Step.Title, "ok": ev.Step.Status == core.StepOK})
		}
	case core.EvTurnDone:
		if m.inTurn {
			m.broadcast("turn_done", map[string]any{"request": m.request, "reply": m.reply,
				"cancelled": ev.Usage != nil && ev.Usage.Cancelled})
		}
		m.inTurn = false
	case core.EvError:
		if m.inTurn {
			m.broadcast("turn_failed", map[string]any{"request": m.request, "error": ev.Text})
		}
		m.inTurn = false
	}
}

func (m *Manager) broadcast(name string, fields map[string]any) {
	for _, in := range m.running() {
		in.queue(event{name: name, fields: fields})
	}
}

func (m *Manager) running() []*instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*instance
	for _, r := range m.records {
		if r.in != nil {
			out = append(out, r.in)
		}
	}
	return out
}

func (m *Manager) find(id string) (*instance, core.PluginInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.records[id]
	if r == nil {
		return nil, core.PluginInfo{}, false
	}
	return r.in, r.info(), true
}

// viewEvent is called on the UI thread.
func (m *Manager) viewEvent(ev core.ViewEvent) {
	in, _, _ := m.find(ev.Plugin)
	if in == nil {
		return
	}
	f := map[string]any{"view": ev.View, "kind": string(ev.Kind)}
	if ev.Columns > 0 {
		f["columns"] = int64(ev.Columns)
	}
	mayAsk := false
	switch ev.Kind {
	case core.ViewKey:
		f["key"] = ev.Key
		mayAsk = true
	case core.ViewSelect:
		f["index"] = int64(ev.Index)
		mayAsk = true
	case core.ViewPress:
		f["item"] = ev.Item
		mayAsk = true
	case core.ViewMessage:
		in.pageMessage(ev)
		return
	case core.ViewClosed:
		if !in.viewClosed(ev.View) {
			return // replaced or closed by the plugin meanwhile
		}
	default:
		return
	}
	in.queue(event{name: "view", fields: f, mayAsk: mayAsk})
}

// Send hands a plugin a message from another program and returns its answer.
func (m *Manager) Send(ctx context.Context, id, text string) (string, error) {
	if len(text) > maxMessage {
		return "", fmt.Errorf("the message is larger than %d MB", maxMessage>>20)
	}
	in, info, ok := m.find(id)
	switch {
	case !ok:
		return "", fmt.Errorf("there is no plugin %q", clip(id, 40))
	case !info.Enabled:
		return "", fmt.Errorf("%s is turned off; turn it on with: fazai plugin on %s", info.Name, id)
	case in == nil:
		return "", fmt.Errorf("%s isn't running: %s", info.Name, info.Error)
	case len(in.handlers["message"]) == 0:
		return "", fmt.Errorf("%s doesn't take messages", info.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, eventTimeout+stopGrace)
	defer cancel()
	ch := make(chan messageReply, 1)
	if !in.queue(event{name: "message", fields: map[string]any{"text": text}, reply: ch}) {
		return "", fmt.Errorf("%s is too busy", info.Name)
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return "", fmt.Errorf("%s: %s", info.Name, in.errText(r.err))
		}
		return r.text, nil
	case <-in.ctx.Done():
		return "", fmt.Errorf("%s: %w", info.Name, errStopped)
	case <-ctx.Done():
		return "", fmt.Errorf("%s didn't answer in time", info.Name)
	}
}

// watchLinks reloads plugins under development when their files change.
func (m *Manager) watchLinks() {
	for sleep(m.ctx, 2*time.Second) == nil {
		m.mu.Lock()
		linked := map[string]*record{}
		for id, r := range m.records {
			if r.entry.Link != "" && r.enabled {
				linked[id] = r
			}
		}
		m.mu.Unlock()
		for id, r := range linked {
			if folderStamp(r.entry.Link) == r.stamp {
				continue
			}
			m.mu.Lock()
			in := r.in
			m.mu.Unlock()
			if in != nil && in.calling.Load() {
				continue // the user is being asked, or a tool runs: afterwards
			}
			m.opMu.Lock()
			if m.current(id) == r && m.ctx.Err() == nil {
				m.log.Info("plugin files changed: loading it again", "plugin", id)
				if err := m.refresh(id, "its files"); err != nil {
					m.log.Error("plugins", "err", err)
				}
			}
			m.opMu.Unlock()
		}
	}
}

func (m *Manager) current(id string) *record {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.records[id]
}

// folderStamp changes when a file in dir does.
func folderStamp(dir string) string {
	h := sha256.New()
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if n++; n > 2*maxFiles || err != nil {
			return fs.SkipAll
		}
		if ignoredName(d.Name()) && d.IsDir() {
			return fs.SkipDir
		}
		if info, err := d.Info(); err == nil && !d.IsDir() {
			fmt.Fprintf(h, "%s\x00%d\x00%d\x00", p, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return string(h.Sum(nil))
}
