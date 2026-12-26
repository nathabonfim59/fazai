package plugins_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/plugin"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/plugins"
)

// stage keeps what plugins draw.
type stage struct {
	mu     sync.Mutex
	views  map[string]core.View // by plugin
	posts  []string
	events func(core.ViewEvent)
}

func (s *stage) ShowView(v core.View) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[v.Plugin] = v
	return nil
}
func (s *stage) CloseView(plugin, _ string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.views, plugin)
}
func (s *stage) PostToView(_, _, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posts = append(s.posts, data)
}
func (s *stage) lastPost() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.posts) == 0 {
		return ""
	}
	return s.posts[len(s.posts)-1]
}
func (s *stage) HTMLStatus() string { return "" }
func (s *stage) SetViewEvents(fn func(core.ViewEvent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = fn
}

// host is the real plugin host around one plugin, with a stage, an agent and tools that only
// take notes.
type host struct {
	*testing.T
	m     *plugin.Manager
	id    string
	home  string
	stage *stage
	ctx   context.Context

	mu      sync.Mutex
	html    bool
	asked   []string
	said    []string
	called  []string
	folders []string // questions about a folder
	refuse  bool     // what the user answers to them
	answer  func(tool string, args map[string]any) (string, error)
}

func start(t *testing.T, builtIn fs.FS, id string, net plugin.Network) *host {
	t.Helper()
	base := t.TempDir()
	h := &host{T: t, id: id, home: filepath.Join(base, "home"), stage: &stage{views: map[string]core.View{}}, html: true}
	bin := filepath.Join(base, "bin")
	for _, d := range []string{h.home, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m, err := plugin.New(plugin.Options{
		StateDir: filepath.Join(base, "state"), ConfigDir: filepath.Join(base, "config"), Home: h.home,
		BuiltIn: builtIn, Stage: h.stage, Network: net,
		Logger:  slog.New(slog.NewTextHandler(t.Output(), nil)),
		Environ: func() []string { return []string{"PATH=" + bin, "HOME=" + h.home} },
		Notify:  func(s string) { h.note(&h.said, s) },
		Ask:     func(s string) bool { h.note(&h.asked, s); return true },
		AllowHTML: func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.html
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	h.m = m
	h.ctx = tools.WithInvoker(t.Context(), func(_ context.Context, name string, raw json.RawMessage) (mcp.CallResult, error) {
		h.note(&h.called, name+" "+string(raw))
		if name == "plugin_folder" { // the host's own question, for fazai.allow
			p, ok, err := h.m.Tools().Prepare(t.Context(), name, raw)
			if !ok || err != nil || !p.AlwaysAsk {
				return mcp.CallResult{}, fmt.Errorf("%s: %v %v", name, ok, err)
			}
			h.note(&h.folders, strings.Split(p.Step.Detail, "\n")[0])
			if h.refuse {
				return mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: "The user denied this action; it was not performed."}}, IsError: true}, nil
			}
			return p.Run(t.Context())
		}
		var args map[string]any
		if err := json.Unmarshal(raw, &args); err != nil {
			return mcp.CallResult{}, err
		}
		text, err := h.answer(name, args)
		if err != nil {
			text = err.Error()
		}
		return mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: text}}, IsError: err != nil}, nil
	})
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Start waits a second at most, and a slow computer goes on loading after it.
	loading := func(p core.PluginInfo) bool { return p.Enabled && p.Error == "" && len(p.Tools) == 0 }
	for end := time.Now().Add(20 * time.Second); slices.ContainsFunc(m.List(), loading) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	return h
}

func (h *host) note(list *[]string, s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	*list = append(*list, s)
}

func (h *host) last(list *[]string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(*list) == 0 {
		return ""
	}
	return (*list)[len(*list)-1]
}

// install puts files in place as a zip from someone else, and turns the plugin on.
func (h *host) install(files map[string][]byte) {
	h.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err == nil {
			_, err = w.Write(data)
		}
		if err != nil {
			h.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		h.Fatal(err)
	}
	path := filepath.Join(h.TempDir(), "plugin.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		h.Fatal(err)
	}
	res, err := h.m.Install(path, false)
	if err != nil {
		h.Fatal(err)
	}
	if err := h.m.Enable(h.id, res.Info.Hash); err != nil {
		h.Fatal(err)
	}
}

func (h *host) info() plugin.Info {
	h.Helper()
	i, err := h.m.Info(h.id)
	if err != nil {
		h.Fatal(err)
	}
	return i
}

// both runs fn with a plugin as it comes with fazai, and as the same files under another id from
// a zip: it may not know its own id, nor get anything for being built in.
func both(t *testing.T, id string, fn func(*host)) {
	t.Run("built in", func(t *testing.T) { fn(start(t, plugins.FS, id, plugin.Network{})) })
	t.Run("from a zip", func(t *testing.T) {
		h := start(t, nil, "other-"+id, plugin.Network{})
		files := map[string][]byte{}
		entries, err := fs.ReadDir(plugins.FS, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			data, err := fs.ReadFile(plugins.FS, id+"/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			if e.Name() == "plugin.json" {
				data = bytes.Replace(data, []byte(`"id": "`+id), []byte(`"id": "other-`+id), 1)
			}
			files[e.Name()] = data
		}
		h.install(files)
		fn(h)
	})
}

func (h *host) prepare(tool, args string) tools.Prepared {
	h.Helper()
	p, ok, err := h.m.Tools().Prepare(h.ctx, strings.ReplaceAll(h.id, "-", "_")+"_"+tool, json.RawMessage(args))
	if !ok || err != nil {
		h.Fatalf("%s: found %v, error %v", tool, ok, err)
	}
	return p
}

// use runs a tool as the agent does. A tool's own error is returned as text after "ERROR ".
func (h *host) use(tool, args string) (string, []mcp.Content) {
	h.Helper()
	res, err := h.prepare(tool, args).Run(h.ctx)
	if err != nil {
		return "ERROR " + err.Error(), nil
	}
	var texts []string
	for _, c := range res.Content {
		if c.Type == "text" {
			texts = append(texts, c.Text)
		}
	}
	s := strings.Join(texts, "\n")
	if res.IsError {
		s = "ERROR " + s
	}
	return s, res.Content
}

// say runs a phrase; it answers what is shown, or "ask: …" for what goes to the agent.
func (h *host) say(text string) string {
	h.Helper()
	act, ok := h.m.Match(text)
	if !ok {
		h.Fatalf("no phrase takes %q", text)
	}
	res, err := act.Run(h.ctx)
	switch {
	case err != nil:
		return "ERROR " + err.Error()
	case res.Ask != "":
		return "ask: " + res.Ask
	}
	return res.Say
}

func (h *host) view() core.View {
	h.stage.mu.Lock()
	defer h.stage.mu.Unlock()
	return h.stage.views[h.id]
}

func (h *host) event(ev core.ViewEvent) {
	ev.Plugin, ev.View = h.id, h.view().ID
	h.stage.mu.Lock()
	fn := h.stage.events
	h.stage.mu.Unlock()
	fn(ev)
}

func (h *host) wait(what string, ok func() bool) {
	h.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			h.Fatal("timed out: " + what)
		}
	}
}

func (h *host) has(s, part string) {
	h.Helper()
	if !strings.Contains(s, part) {
		h.Fatalf("%q isn't in:\n%s", part, s)
	}
}

func (h *host) file(path string, data []byte) string {
	h.Helper()
	path = filepath.Join(h.home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		h.Fatal(err)
	}
	return path
}

// find returns the first item, at any depth, that fits.
func find(items []core.ViewItem, fits func(core.ViewItem) bool) *core.ViewItem {
	for i := range items {
		if fits(items[i]) {
			return &items[i]
		}
		if in := find(items[i].Items, fits); in != nil {
			return in
		}
	}
	return nil
}

func kind(k core.ViewItemKind) func(core.ViewItem) bool {
	return func(it core.ViewItem) bool { return it.Kind == k }
}
func button(id string) func(core.ViewItem) bool {
	return func(it core.ViewItem) bool { return it.Kind == core.ItemButton && it.ID == id }
}

func picture(t *testing.T) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 6))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAllLoad(t *testing.T) {
	h := start(t, plugins.FS, "", plugin.Network{})
	want := map[string]int{"automations": 6, "browser": 0, "canvas": 5, "gallery": 4, "notes": 3, "ttb": 11}
	for _, p := range h.m.List() {
		n := len(p.Tools)
		if p.ID == "browser" {
			if n == 0 {
				t.Error("browser: no tools")
			}
			n = 0
		}
		if p.Error != "" || !p.Enabled || n != want[p.ID] {
			t.Errorf("%s: enabled %v, error %q, tools %v", p.ID, p.Enabled, p.Error, p.Tools)
		}
		delete(want, p.ID)
	}
	if len(want) > 0 {
		t.Errorf("missing: %v", want)
	}
}

func TestGallery(t *testing.T) {
	both(t, "gallery", func(h *host) {
		pic := picture(h.T)
		h.file("Pictures/app/screen 10.png", pic)
		h.file("Pictures/app/screen 2.png", pic)
		h.file("Pictures/app/broken.png", []byte("not a picture"))
		h.file("Pictures/app/plan.md", []byte("# Plan\n\nMake it **big**.\n\n- one\n\n```\ncode\n```\n"))
		h.file("Pictures/app/clip.mp4", []byte("\x00\x01"))
		h.file("Pictures/app/binary.txt", []byte("a\x00b"))
		h.file("Pictures/app/.hidden.png", pic)
		h.file("Pictures/app/old/deep.png", pic)
		h.file("Documents/long.txt", []byte(strings.Repeat("a line\n", 1000)))
		h.file("secret.png", pic)

		// By voice, without the agent.
		if s := h.say("Show me the files in app in my pictures"); s != "" {
			h.Fatal(s)
		}
		v := h.view()
		var titles []string
		for _, it := range v.Items {
			titles = append(titles, it.Title)
		}
		if got := strings.Join(titles, ","); v.Layout != core.LayoutGrid || got != "binary.txt,broken,clip.mp4,plan.md,screen 2,screen 10" {
			h.Fatalf("%s: %s", v.Layout, got)
		}
		h.has(v.Items[2].Text, "Video MP4 · 2 B · ")
		h.event(core.ViewEvent{Kind: core.ViewSelect, Index: 4})
		h.wait("the file opens", func() bool { return h.view().Layout == core.LayoutSlides })
		v = h.view()
		if v.Subtitle != "4 of 6" || find(v.Items, kind(core.ItemCode)) == nil ||
			find(v.Items, func(it core.ViewItem) bool { return it.Text == "Make it big." }) == nil {
			h.Fatalf("Markdown: %+v", v)
		}
		h.event(core.ViewEvent{Kind: core.ViewPress, Item: "next"})
		h.wait("next", func() bool { return h.view().Subtitle == "5 of 6" })
		if it := find(h.view().Items, kind(core.ItemImage)); it == nil || it.Weight != 3 {
			h.Fatalf("no large image: %+v", h.view().Items)
		}
		h.event(core.ViewEvent{Kind: core.ViewPress, Item: "like"})
		h.wait("like", func() bool { return find(h.view().Items, button("like")).Tone == "ok" })
		if s := h.say("anota deixar o título maior"); s != "Anotado" {
			h.Fatal(s)
		}
		text, content := h.use("current", "{}")
		h.has(text, "The user's note: deixar o título maior")
		h.has(text, "The user's verdict: Liked")
		if !slices.ContainsFunc(content, func(c mcp.Content) bool { return c.Type == "image" }) {
			h.Error("no picture for the agent")
		}
		h.has(h.m.TurnContext(h.Context(), "x"), "screen 2.png")
		for _, s := range []string{"primeiro", "next", "next"} { // text that isn't, a broken picture, a video
			h.say(s)
			if find(h.view().Items, func(it core.ViewItem) bool { return it.Kind == core.ItemCard }) == nil {
				t := h.view()
				if !strings.HasPrefix(t.Subtitle, "2") { // whether a broken picture is found is up to the UI
					h.Errorf("%s: no card: %+v", t.Subtitle, t.Items)
				}
			}
		}

		// Files and folders, filters, and what can't be opened.
		text, _ = h.use("open", `{"paths":["~/Documents/long.txt","~/Pictures/app","~/nothing","~/secret.png"],"extensions":["image"],"name":"*e*","subfolders":1}`)
		h.has(text, "The gallery shows 5 files.")
		h.has(text, own("Left out: There is nothing at ~/nothing"))
		h.has(text, own("Left out: Can't open ~/secret.png"))
		if find(h.view().Items, func(it core.ViewItem) bool { return it.Text == "Only the start of the file is shown" }) == nil {
			h.Error("a long text doesn't say it was cut")
		}
		text, _ = h.use("open", `{"paths":["~/secret.png"]}`)
		h.has(text, "ERROR")
		h.has(text, "The gallery reads")
		// Another folder is asked about, once.
		h.file("Work/designs/one.png", pic)
		h.refuse = true
		text, _ = h.use("open", `{"paths":["~/Work/designs"]}`)
		h.has(text, "the user didn't allow it")
		if s := h.say("show me the files in ~/Work/designs"); s != "Without access to that folder" {
			h.Error(s)
		}
		h.refuse = false
		text, _ = h.use("open", `{"paths":["~/Work/designs/one.png"]}`)
		h.has(text, "The gallery shows 1 file.")
		h.has(h.last(&h.folders), own(" read ~/Work/designs, from now on"))
		asked := len(h.folders)
		h.say("show me the files in ~/Work/designs")
		if v := h.view(); len(v.Items) != 1 || len(h.folders) != asked {
			h.Errorf("asked again, or not shown: %+v %q", v, h.folders)
		}

		// Moving in the overview by rows, pictures loaded ahead, and the file in its app.
		h.say("show me the files in app in my pictures")
		h.event(core.ViewEvent{Kind: core.ViewKey, Key: "down", Columns: 4})
		h.wait("a row down", func() bool { return h.view().Index == 5 })
		h.say("this one")
		if v := h.view(); len(v.Preload) != 1 || !strings.HasSuffix(v.Preload[0], "screen 10.png") {
			h.Errorf("preload %q", v.Preload)
		}
		h.answer = func(string, map[string]any) (string, error) {
			return "", fmt.Errorf("The user denied this action; it was not performed.")
		}
		if s := h.say("open it"); s != "Not opened" || h.view().ID == "" {
			h.Error(s)
		}
		h.answer = func(string, map[string]any) (string, error) { return "Opened", nil }
		h.event(core.ViewEvent{Kind: core.ViewPress, Item: "open"})
		h.wait("the button", func() bool { return h.last(&h.asked) != "" })
		h.has(h.say(h.last(&h.asked)), "Opened")
		h.has(h.last(&h.called), `screen 2.png"`)
		if h.view().ID != "" {
			h.Error("the gallery covers the app")
		}
		if s := h.say("show me the files in my trip"); s != "ask: show me the files in my trip" {
			h.Error(s)
		}
		for i := range 305 {
			h.file(fmt.Sprintf("Downloads/f%03d.pdf", i), nil)
		}
		h.say("mostra os arquivos em downloads")
		if v := h.view(); len(v.Items) != 300 || v.Subtitle != "1 de 300 · mais 5 não aparecem" {
			h.Errorf("%d: %s", len(v.Items), v.Subtitle)
		}
		h.say("fechar")
		if h.view().ID != "" {
			h.Error("still open")
		}
	})
}

func TestCanvas(t *testing.T) {
	both(t, "canvas", func(h *host) {
		h.file("Pictures/a.png", picture(h.T))
		show := `{"title":"Two designs","content":{"items":[{"kind":"row","items":[
			{"kind":"card","title":"A","weight":1,"items":[{"kind":"image","path":"~/Pictures/a.png"},{"kind":"button","id":"a","text":"Choose A","tone":null}]},
			{"kind":"card","title":"B","weight":1,"items":[{"kind":"text","tone":"warn","text":"Small buttons"}]}]}]}}`
		text, _ := h.use("show", show)
		h.has(text, "It is on the user's screen")
		if v := h.view(); v.Title != "Two designs" || v.Layout != core.LayoutStack || find(v.Items, kind(core.ItemImage)) == nil {
			h.Fatalf("%+v", v)
		}
		h.event(core.ViewEvent{Kind: core.ViewPress, Item: "a"})
		h.wait("the choice", func() bool { return h.last(&h.asked) != "" })
		h.has(h.last(&h.asked), "I pressed “Choose A” on the screen “Two designs”.")
		text, _ = h.use("input", "{}")
		h.has(text, "The user pressed “Choose A”")
		text, _ = h.use("show", `{"title":"x","content":{"items":[{"kind":"row","items":[{"kind":"pie"}]}]}}`)
		h.has(text, "ERROR items[1].items[1]")
		text, _ = h.use("show", `{"title":"x","content":{"items":[{"kind":"image","path":"~/x.png"}]}}`)
		h.has(text, "some images aren't:\nitems[1]: ")
		h.file("Work/b.png", picture(h.T))
		text, _ = h.use("show", `{"title":"x","content":{"items":[{"kind":"row","items":[{"kind":"image","path":"~/Work/b.png"}]}]}}`)
		h.has(h.last(&h.folders), own(" read ~/Work, from now on"))
		if text != "It is on the user's screen." {
			h.Error(text)
		}

		h.use("show", `{"title":"Steps","layout":"slides","content":{"items":[{"kind":"text","text":"1"},{"kind":"text","text":"2"}]}}`)
		h.say("next")
		if v := h.view(); v.Index != 2 {
			h.Errorf("next: %+v", v)
		}
		h.use("show", show)
		h.use("show", `{"title":"x","content":{"items":[{"kind":"pie"}]}}`)

		// A failed one leaves the last good one to save.
		h.has(h.say("save this screen as pricing"), "Saved")

		text, _ = h.use("page", `{"title":"Chart","html":"<img src=a.png><script>fazai.send(1)</script>","files":["~/Pictures/a.png"]}`)
		h.has(text, "The page is on the user's screen")
		v := h.view()
		h.has(v.HTML, "<img src=a.png>")
		if _, err := os.Stat(filepath.Join(v.Assets, "a.png")); err != nil {
			h.Error(err)
		}
		h.event(core.ViewEvent{Kind: core.ViewMessage, Data: `{"picked":3}`})
		h.wait("the message", func() bool { s, _ := h.use("input", "{}"); return strings.Contains(s, `{"picked":3}`) })
		h.event(core.ViewEvent{Kind: core.ViewMessage, Data: `{"ask":"Explain\nbar 3"}`})
		h.wait("the request", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.asked) > 1 })
		if s := h.last(&h.asked); s != "The page “Chart” sent: Explain bar 3" {
			h.Error(s)
		}
		h.use("post", `{"data":{"bars":[1,2]}}`)
		if s := h.stage.lastPost(); s != `{"bars":[1,2]}` {
			h.Error(s)
		}
		h.has(h.say("salva essa tela como Gráfico"), "salva")
		h.say("fechar")

		// Saved ones come back without the agent, a page only while pages are allowed.
		h.say("open screen pricing")
		if v := h.view(); v.HTML != "" || find(v.Items, button("a")) == nil {
			h.Errorf("%+v", v)
		}
		h.say("abre a tela grafico")
		if v := h.view(); !strings.Contains(v.HTML, "<img") || v.Assets == "" {
			h.Errorf("%+v", v)
		}
		if s := h.say("open screen settings"); s != "ask: open screen settings" {
			h.Error(s)
		}
		h.mu.Lock()
		h.html = false
		h.mu.Unlock()
		h.m.SettingsChanged()
		h.has(h.say("open screen gráfico"), "ERROR")
		if tools := h.info().Tools; len(tools) != 3 {
			h.Errorf("with pages off: %v", tools)
		}
		h.use("show", show)
		h.has(h.say("delete screen pricing"), "deleted")
		if s := h.say("my screens"); s != "Gráfico" {
			h.Error(s)
		}
	})
}

func TestNotes(t *testing.T) {
	both(t, "notes", func(h *host) {
		p := h.prepare("add", `{"app":"Slack","note":"Write in English"}`)
		h.has(p.Step.Detail, "Write in English")
		if !p.MandatoryApproval {
			h.Error("saved without asking")
		}
		h.use("add", `{"app":"Slack","note":"Write in English"}`)
		h.has(h.say("No Gmail sempre assine como Ana"), "Anotado para Gmail")
		ctx := h.m.TurnContext(h.Context(), "x")
		h.has(ctx, "Write in English")
		h.has(ctx, "Sempre assine como Ana")
		h.say("my notes")
		if h.view().ID == "" {
			h.Error("no list")
		}
	})
}

func TestAutomations(t *testing.T) {
	both(t, "automations", func(h *host) {
		h.answer = func(tool string, _ map[string]any) (string, error) {
			switch tool {
			case "open_url":
				return "Opened.", nil
			case "browser_tabs":
				return `1 tabs` + "\n" + `tab 5 window 1 active=true title="x" url="https://www.youtube.com/results"`, nil
			case "browser_snapshot":
				return "snapshot s1\ninteractive:\n  @e2 link \"Daft Punk mix\"", nil
			case "browser_click":
				return "Clicked.", nil
			}
			return "", fmt.Errorf("no answer for %s", tool)
		}
		save := `{"name":"Search music","phrases":["search music for {query}"],"steps":{"steps":[
			{"kind":"tool","tool":"open_url","args":{"url":"https://www.youtube.com/results?search_query={query}"}},
			{"kind":"browser_click","site":"youtube.com","role":"link","name":"{query}","match":"contains","nth":1}]}}`
		p := h.prepare("save", save)
		h.has(p.Step.Detail, "1. Open https://www.youtube.com/results?search_query={query}")
		if !p.MandatoryApproval {
			h.Error("saved without asking")
		}
		text, _ := h.use("save", save)
		h.has(text, "Saved")
		if s := h.say("search music for Daft Punk"); strings.HasPrefix(s, "ERROR") {
			h.Fatal(s)
		}
		h.mu.Lock()
		called := strings.Join(h.called, "\n")
		h.mu.Unlock()
		h.has(called, "Daft%20Punk")
		h.has(h.last(&h.called), `"ref":"@e2"`)
		h.say("my automations")
		h.event(core.ViewEvent{Kind: core.ViewSelect, Index: 1})
		h.answer = func(string, map[string]any) (string, error) { return "", fmt.Errorf("The user declined") }
		h.has(h.say("run search music with abba"), "The user declined")
		h.has(h.say("let the agent finish"), "ask: ")
		// After a no there is nothing to hand over.
		h.answer = func(string, map[string]any) (string, error) {
			return "", fmt.Errorf("The user denied this action; it was not performed.")
		}
		h.has(h.say("run search music with abba"), "Stopped at step 1 of 2, which you didn't allow")
		if _, ok := h.m.Match("let the agent finish"); ok {
			h.Error("offers to hand over what the user refused")
		}
	})
}

// TestMain lets this program stand in for ttb: a copy of it by that name runs on every system.
func TestMain(m *testing.M) {
	if name, _, _ := strings.Cut(filepath.Base(os.Args[0]), "."); name == "ttb" {
		os.Exit(standInTtb(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func standInTtb(args []string) int {
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	log, err := os.OpenFile(filepath.Join(filepath.Dir(self), "argv"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer log.Close()
	line := strings.Join(args, " ")
	fmt.Fprintln(log, line)
	switch {
	case line == "pane ls --json":
		fmt.Println(`{"panes":[{"pane":3,"workspace":1,"tab":2,"orphan":false,"title":"zsh","cwd":"/w/api","pid":1,"rows":24,"cols":80,"live":true}]}`)
	case line == "agents --json":
		fmt.Println(`{"agents":[{"pane":3,"agent":"claude","status":"waiting","message":"","prompt":"Allow Bash?","handled":false,"title":"","workspace":1,"cwd":"/w/api","session_id":"","launch":"claude","for_secs":5,"since_ms":1}],"diagnostics":[]}`)
	case strings.HasPrefix(line, "send"):
		in, _ := io.ReadAll(os.Stdin)
		fmt.Fprintf(log, "stdin: %s\n", in)
		fmt.Println(`{"pane":3,"sent":null,"enter":true,"keys":1}`)
	default:
		fmt.Fprintln(os.Stderr, "ttb: ?")
		return 1
	}
	return 0
}

// own writes a path ~/… in a text as people see it on this system.
func own(s string) string {
	return regexp.MustCompile(`~(/[^/ ,]+)+`).ReplaceAllStringFunc(s, filepath.FromSlash)
}

// A saved command keeps its shell: the same text means something else in the other one.
func TestAutomationsKeepTheShell(t *testing.T) {
	both(t, "automations", func(h *host) {
		h.answer = func(string, map[string]any) (string, error) { return "Exit code 0.", nil }
		save := `{"name":"Tidy up","phrases":["tidy up"],"steps":{"steps":[
			{"kind":"tool","tool":"run_command","args":{"command":"Get-Date","shell":"%s"}}]}}`
		if _, _, err := h.m.Tools().Prepare(h.ctx, strings.ReplaceAll(h.id, "-", "_")+"_save", json.RawMessage(fmt.Sprintf(save, "bash"))); err == nil {
			h.Error("another shell can be saved")
		}
		save = fmt.Sprintf(save, "powershell")
		h.has(h.prepare("save", save).Step.Detail, "1. Run the command in PowerShell: Get-Date")
		text, _ := h.use("save", save)
		h.has(text, "Saved")
		h.say("tidy up")
		h.has(h.last(&h.called), `"shell":"powershell"`)
	})
}

func TestTtb(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stub, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "ttb"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	both(t, "ttb", func(h *host) {
		text, _ := h.use("agents", "{}")
		h.has(text, "ttb isn't installed")
		if err := os.WriteFile(filepath.Join(h.home, "../bin", name), stub, 0o755); err != nil {
			h.Fatal(err)
		}
		h.has(h.say("what are my agents doing"), "claude in api is waiting for you: Allow Bash?")
		p := h.prepare("send", `{"pane":"%3","text":"--yes","enter":true}`)
		h.has(p.Step.Detail, "--yes")
		if !p.MandatoryApproval {
			h.Error("types without asking")
		}
		text, _ = h.use("send", `{"pane":"%3","text":"--yes","enter":true}`)
		h.has(text, "pressed Enter")
		log, err := os.ReadFile(filepath.Join(h.home, "../bin/argv"))
		if err != nil {
			h.Fatal(err)
		}
		h.has(string(log), "send %3 --stdin --json --enter\nstdin: --yes")
		h.say("follow my agents")
		if v := h.view(); v.Mode != core.ViewPanel {
			h.Errorf("%+v", v)
		}
		h.say("stop following my agents")
	})
}

// Built-in plugins may not know what they are called, nor name another program.
func TestNoOwnNames(t *testing.T) {
	bad := regexp.MustCompile(`\b(automations|canvas|gallery|notes|ttb)_[a-z]|tty59|ttb59`)
	err := fs.WalkDir(plugins.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(plugins.FS, p)
		if m := bad.Find(data); m != nil {
			t.Errorf("%s: %s", p, m)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// example cuts a plugin's files out of docs/plugins.md, so what people copy is what runs here.
func example(t *testing.T, heading string) map[string][]byte {
	t.Helper()
	page, err := os.ReadFile("../docs/plugins.md")
	if err != nil {
		t.Fatal(err)
	}
	_, part, ok := strings.Cut(string(page), "\n## "+heading+"\n")
	if !ok {
		t.Fatalf("no %q in docs/plugins.md", heading)
	}
	part, _, _ = strings.Cut(part, "\n## ")
	files := map[string][]byte{}
	for _, m := range regexp.MustCompile("(?s)`([\\w.]+)`:\n\n```\\w+\n(.*?)\n```").FindAllStringSubmatch(part, -1) {
		files[m[1]] = []byte(m[2])
	}
	return files
}

// service answers for api.example.com.
func service(t *testing.T, fn http.HandlerFunc) plugin.Network {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "api.example.com" || r.Header.Get("Authorization") != "Bearer key-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fn(w, r)
	}))
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate()) // httptest's certificate is for example.com
	return plugin.Network{
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLS: &tls.Config{RootCAs: roots},
	}
}

func TestDocsVideoMaker(t *testing.T) {
	var asked int
	var body string
	h := start(t, nil, "video-maker", service(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			data, _ := io.ReadAll(r.Body)
			body = string(data)
			fmt.Fprint(w, `{"id":"v1"}`)
		case "GET /v1/videos/v1":
			if asked++; asked == 1 {
				fmt.Fprint(w, `{"status":"working","progress":40}`)
				return
			}
			fmt.Fprint(w, `{"status":"done","url":"https://api.example.com/files/v1.mp4"}`)
		case "GET /files/v1.mp4":
			fmt.Fprint(w, "the video")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	h.install(example(t, "Example: a video service"))
	args := `{"prompt":"a paper boat"}`
	if p := h.prepare("make", args); !p.MandatoryApproval {
		t.Error("spends money without asking")
	}
	text, _ := h.use("make", args)
	h.has(text, "Set VIDEO_API_KEY first")
	if err := h.m.SetSecret(h.id, "VIDEO_API_KEY", "key-1"); err != nil {
		t.Fatal(err)
	}
	text, _ = h.use("make", args)
	h.has(text, "Started")
	h.has(body, `"seconds":5`)
	seen := func(s string) func() bool {
		return func() bool {
			return find(h.view().Items, func(it core.ViewItem) bool { return it.Text == s }) != nil
		}
	}
	h.wait("progress", seen("40%"))
	if s := h.say("save the video"); s != "The video isn't ready yet" {
		t.Error(s)
	}
	h.wait("the end", seen("Ready"))
	h.wait("the notice", func() bool { return h.last(&h.said) == "Your video is ready" })
	h.has(h.say("salva o vídeo"), "Saved to Videos/fazai/")
	saved, _ := filepath.Glob(filepath.Join(h.home, "Videos/fazai/*.mp4"))
	if len(saved) != 1 {
		t.Fatalf("saved: %v", saved)
	}
	if data, _ := os.ReadFile(saved[0]); string(data) != "the video" {
		t.Errorf("%q", data)
	}
}

func TestDocsMessage(t *testing.T) {
	h := start(t, nil, "renders", plugin.Network{})
	h.install(example(t, "Example: another program talks to a plugin"))
	for text, want := range map[string]string{`{"file": "scene-12.mp4"}`: "ok", "hello": `error: send {"file": "name"}`, "3": `error: send {"file": "name"}`} {
		if got, err := h.m.Send(t.Context(), h.id, text); err != nil || got != want {
			t.Errorf("%s: %q, %v", text, got, err)
		}
	}
	if got := h.last(&h.said); got != "Render done: scene-12.mp4" {
		t.Error(got)
	}
	if got := h.say("quais renders terminaram"); got != "scene-12.mp4" {
		t.Error(got)
	}
}

func TestDocsPage(t *testing.T) {
	h := start(t, nil, "video-board", service(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"videos":[{"prompt":"a paper boat","status":"done"}]}`)
	}))
	h.install(example(t, "Example: a page of its own"))
	if err := h.m.SetSecret(h.id, "VIDEO_API_KEY", "key-1"); err != nil {
		t.Fatal(err)
	}
	h.say("open the video board")
	h.has(h.view().HTML, "fazai.onmessage")
	h.event(core.ViewEvent{Kind: core.ViewMessage, Data: `{"want":"videos"}`})
	h.wait("the list", func() bool { return strings.Contains(h.stage.lastPost(), "a paper boat") })
	h.event(core.ViewEvent{Kind: core.ViewMessage, Data: `{"again":"a paper boat"}`})
	h.wait("the request", func() bool { return h.last(&h.asked) == "Make this video again: a paper boat" })
	h.mu.Lock()
	h.html = false
	h.mu.Unlock()
	h.m.SettingsChanged()
	h.say("open the video board")
	if v := h.view(); v.HTML != "" || len(v.Items) != 1 || v.Items[0].Title != "a paper boat" {
		t.Errorf("%+v", v)
	}
}

// The user's settings decide what a request leaves open, and which folders have a name.
func TestGallerySettings(t *testing.T) {
	both(t, "gallery", func(h *host) {
		pic := picture(h.T)
		h.file("Pictures/b.png", pic)
		h.file("Pictures/a.png", pic)
		h.file("Pictures/in/c.png", pic)
		h.file("Work/designs/one.png", pic)
		old := time.Now().Add(-time.Hour)
		for _, p := range []string{"Pictures/a.png", "Pictures/in/c.png"} {
			if err := os.Chtimes(filepath.Join(h.home, p), old, old); err != nil {
				h.Fatal(err)
			}
		}
		set := func(key string, value any) {
			h.Helper()
			if err := h.m.SetSetting(h.id, key, value); err != nil {
				h.Fatal(err)
			}
		}
		shows := func(layout core.ViewLayout, titles string) {
			h.Helper()
			text, _ := h.use("current", `{"image":false}`)
			v := h.view()
			var got []string
			for _, it := range v.Items {
				got = append(got, it.Title)
			}
			if v.Layout != layout || layout == core.LayoutGrid && strings.Join(got, ",") != titles || !strings.Contains(text, "file") {
				h.Errorf("%s %q, want %s %s", v.Layout, got, layout, titles)
			}
		}
		h.say("show me the files in pictures")
		shows(core.LayoutGrid, "a,b")
		h.use("open", `{"paths":["~/Pictures"]}`)
		shows(core.LayoutSlides, "")
		set("view", "grid")
		set("sort", "newest")
		set("subfolders", 1.0)
		h.use("open", `{"paths":["~/Pictures"]}`)
		shows(core.LayoutGrid, "b,a,c")
		h.use("open", `{"paths":["~/Pictures"],"subfolders":0,"newest_first":false}`)
		shows(core.LayoutGrid, "a,b")
		h.use("open", `{"paths":["~/Pictures"],"view":"slides"}`)
		shows(core.LayoutSlides, "")
		set("view", "slides")
		h.say("mostra os arquivos em fotos")
		shows(core.LayoutSlides, "")

		// A folder of the user's has its name, without a question; one taken out has neither.
		if s := h.say("show me the files in designs"); !strings.HasPrefix(s, "ask:") {
			h.Error(s)
		}
		set("view", "grid")
		set("folders", []string{"~/Pictures", "~/Work/designs"})
		h.say("show me the files in my designs folder")
		shows(core.LayoutGrid, "one")
		h.say("show me the files in pictures")
		set("folders", []string{"~/Work/designs"})
		h.wait("the pictures to go", func() bool { return find(h.view().Items, kind(core.ItemImage)) == nil })
		h.has(h.view().Items[0].Text, "may not read this folder any more")
		text, _ := h.use("current", "{}")
		h.has(text, "took the gallery's access")
		if len(h.folders) != 0 {
			h.Errorf("asked %q", h.folders)
		}
		text, _ = h.use("open", `{"paths":["~/nothing"]}`)
		h.has(text, own("The gallery reads ~/Work/designs, and"))
	})
}

// The example of the reference does what the reference says.
func TestDocsSettings(t *testing.T) {
	page, err := os.ReadFile("../docs/plugins-api.md")
	if err != nil {
		t.Fatal(err)
	}
	_, part, _ := strings.Cut(string(page), "\n## Settings\n")
	m := regexp.MustCompile("(?s)```json\n(.*?)\n```\n\n```lua\n(.*?)\n```").FindStringSubmatch(part)
	if m == nil {
		t.Fatal("no example")
	}
	h := start(t, plugins.FS, "wall", plugin.Network{})
	h.install(map[string][]byte{
		"plugin.json": []byte(`{"id":"wall","name":"Wall","version":"1","api":1,"permissions":{"ui":true},` + m[1] + `}`),
		"main.lua":    []byte(m[2]),
	})
	for i := range 8 {
		h.file(fmt.Sprintf("Pictures/%d.png", i), picture(t))
	}
	h.say("show my photo wall")
	if v := h.view(); v.Title != "Photos" || len(v.Items) != 6 || v.Items[0].Title != "0.png" {
		t.Errorf("%+v", v)
	}
	if err := h.m.SetSetting("wall", "count", 2.0); err != nil {
		t.Fatal(err)
	}
	h.wait("two pictures", func() bool { return len(h.view().Items) == 2 })
	if err := h.m.SetSetting("wall", "photos", []string{}); err != nil {
		t.Fatal(err)
	}
	h.wait("no pictures", func() bool { return find(h.view().Items, kind(core.ItemImage)) == nil })
}
