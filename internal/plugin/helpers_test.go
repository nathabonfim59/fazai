package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// fakeStage records what plugins draw.
type fakeStage struct {
	mu     sync.Mutex
	views  map[string]core.View
	posts  []string
	events func(core.ViewEvent)
	html   string
}

func (s *fakeStage) ShowView(v core.View) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views == nil {
		s.views = map[string]core.View{}
	}
	s.views[v.Plugin+"/"+v.ID] = v
	return nil
}
func (s *fakeStage) CloseView(plugin, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.views, plugin+"/"+id)
}
func (s *fakeStage) PostToView(plugin, id, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posts = append(s.posts, data)
}
func (s *fakeStage) HTMLStatus() string { return s.html }
func (s *fakeStage) SetViewEvents(fn func(core.ViewEvent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = fn
}
func (s *fakeStage) view(key string) (core.View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[key]
	return v, ok
}
func (s *fakeStage) send(ev core.ViewEvent) {
	s.mu.Lock()
	fn := s.events
	s.mu.Unlock()
	fn(ev)
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// rig is a Manager in folders of its own.
type rig struct {
	*Manager
	t     *testing.T
	stage *fakeStage
	home  string
	state string
	log   *syncBuffer
}

func newRig(t *testing.T, change ...func(*Options)) *rig {
	t.Helper()
	base := t.TempDir()
	r := &rig{t: t, stage: &fakeStage{}, home: filepath.Join(base, "home"), state: filepath.Join(base, "state"), log: &syncBuffer{}}
	if err := os.MkdirAll(r.home, 0o700); err != nil {
		t.Fatal(err)
	}
	opt := Options{StateDir: r.state, ConfigDir: filepath.Join(base, "config"), Home: r.home, Stage: r.stage,
		Logger: slog.New(slog.NewTextHandler(r.log, nil)),
		Environ: func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "ANTHROPIC_API_KEY=sk-leak", "HOME=" + r.home}
		}}
	for _, c := range change {
		c(&opt)
	}
	m, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	r.Manager = m
	t.Cleanup(func() { m.Close() })
	return r
}

func (r *rig) start() *rig {
	r.t.Helper()
	if err := r.Start(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	// Start leaves the slow ones loading, and on a busy machine any plugin is one.
	for end := time.Now().Add(30 * time.Second); !r.settled() && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	return r
}

// settled reports whether each plugin that is on runs, or has said why it doesn't.
func (r *rig) settled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.records {
		if p.enabled && p.in == nil && p.err == "" {
			return false
		}
	}
	return true
}

func manifestJSON(id, permissions string) string {
	if permissions == "" {
		permissions = "{}"
	}
	return fmt.Sprintf(`{"id":%q,"name":"Test %s","version":"1.0.0","api":1,"permissions":%s}`, id, id, permissions)
}

func builtin(id, permissions, code string) fstest.MapFS {
	return fstest.MapFS{
		id + "/plugin.json": {Data: []byte(manifestJSON(id, permissions))},
		id + "/main.lua":    {Data: []byte(code)},
	}
}

func makeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, s := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, filepath.Join(t.TempDir(), "p.zip"), buf.String())
}

func writeFile(t *testing.T, p, s string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func pluginZip(t *testing.T, id, permissions, code string) string {
	return makeZip(t, map[string]string{"plugin.json": manifestJSON(id, permissions), "main.lua": code})
}

// add installs and turns on a plugin and fails the test unless it runs.
func (r *rig) add(id, permissions, code string) {
	r.t.Helper()
	res, err := r.Install(pluginZip(r.t, id, permissions, code), false)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.Enable(id, res.Info.Hash); err != nil {
		r.t.Fatal(err)
	}
	if i := r.get(id); i.Error != "" {
		r.t.Fatalf("%s: %s", id, i.Error)
	}
}

func (r *rig) get(id string) Info {
	r.t.Helper()
	i, err := r.Info(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return i
}

func (r *rig) call(ctx context.Context, name, args string) (string, error) {
	p, ok, err := r.Tools().Prepare(ctx, name, json.RawMessage(args))
	if !ok {
		return "", fmt.Errorf("no tool %s", name)
	}
	if err != nil {
		return "", err
	}
	res, err := p.Run(ctx)
	if err != nil {
		return "", err
	}
	text := resultText(res)
	if res.IsError {
		return "", fmt.Errorf("%s", text)
	}
	return text, nil
}

func resultText(res mcp.CallResult) string {
	var parts []string
	for _, c := range res.Content {
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, "\n")
}

// eval runs code as the body of a tool of a new plugin with the given permissions.
func (r *rig) eval(permissions, body string) (string, error) {
	r.t.Helper()
	r.t.Cleanup(func() {})
	id := fmt.Sprintf("eval-%d", time.Now().UnixNano())
	r.add(id, permissions, `fazai.tool { name = "t", description = "d", run = function(args) `+body+` end }`)
	defer r.Remove(id)
	return r.call(r.ctx, fullToolName(id, "t"), "{}")
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one with %q", part)
	}
	if !strings.Contains(err.Error(), part) {
		t.Fatalf("error %q, want one with %q", err, part)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting: %s", what)
}

var (
	_ fs.FS           = fstest.MapFS{}
	_ core.Stage      = (*fakeStage)(nil)
	_ tools.Source    = source{}
	_ context.Context = context.Background()
)

// accessFor is the file access of a plugin with these permissions and no choices of the user.
func accessFor(p *Permissions, home, dataDir, pluginDir string, protected []string) *fileAccess {
	a := newFileAccess(home, dataDir, pluginDir, protected)
	mf := &Manifest{Permissions: *p}
	var you choices
	for _, g := range accessOf(mf, home, you, false).grants {
		if at, err := findPlace(home, nil, protected, g.path, g.file); err == nil {
			you.places = append(you.places, at)
		}
	}
	a.now.Store(accessOf(mf, home, you, false))
	return a
}

// link makes a link, or a junction where a folder's link needs a privilege. It is gone before the
// test's folder is: Wine's os.RemoveAll follows links.
func link(t *testing.T, to, at string) {
	t.Helper()
	err := os.Symlink(to, at)
	if err != nil && runtime.GOOS == "windows" {
		full := to
		if !filepath.IsAbs(to) {
			full = filepath.Join(filepath.Dir(at), to)
		}
		if info, serr := os.Stat(full); serr == nil && info.IsDir() {
			junction(t, full, at)
			return
		}
	}
	if errors.Is(err, os.ErrPermission) || err != nil && runtime.GOOS == "windows" {
		t.Skipf("this account can't make links to files: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if info, err := os.Lstat(at); err == nil && !info.IsDir() {
			_ = os.Remove(at)
		}
	})
}

var homePath = regexp.MustCompile(`~(/[^/ ,"\n]+)+`)

// own writes the paths ~/… in a text as people see them on this system.
func own(s string) string {
	return homePath.ReplaceAllStringFunc(s, filepath.FromSlash)
}

// inJSON is a string as JSON has it, quotes included; so does Lua.
func inJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}
