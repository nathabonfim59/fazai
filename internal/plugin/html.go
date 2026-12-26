package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
)

// HTML pages: a view whose content is a page the plugin wrote. The page is untrusted, so all it
// can do is exchange messages with its plugin, which keeps its own permissions.

const (
	maxHTML        = 2 << 20
	maxPageMessage = 1 << 20
	// Messages waiting for a plugin. The page can send without end, so the rest is dropped.
	maxPagePending = 64
	maxPageBytes   = 4 << 20
	// pageAskPause spaces the requests a page's messages can start: unlike a key or a click, a
	// message doesn't prove that the user did anything.
	pageAskPause = 10 * time.Second
)

const settingOff = "“Custom HTML screens” is off in fazai's settings"

// htmlOff says why HTML pages can't be shown, or "" when they can. It asks the hooks, which may
// lock the controller, so it must be called without any of the Manager's locks.
func (m *Manager) htmlOff() string {
	switch {
	case m.opt.AllowHTML == nil || !m.opt.AllowHTML():
		return settingOff
	case m.opt.Stage == nil:
		return "views can't be drawn here"
	}
	return strings.TrimSuffix(m.opt.Stage.HTMLStatus(), ".")
}

// SettingsChanged looks again at whether HTML pages can be shown. When that changed, tools with
// needs = "html" appear or disappear and plugins get an html_changed event. HandleEvent calls it
// for core.EvSettings.
func (m *Manager) SettingsChanged() {
	m.htmlMu.Lock()
	defer m.htmlMu.Unlock()
	on := m.htmlOff() == ""
	if m.htmlOn.Swap(on) == on {
		return
	}
	m.publish()
	for _, in := range m.running() {
		if !on {
			in.closePage()
		}
		if in.b.manifest.Permissions.HTML {
			in.queue(event{name: "html_changed", fields: map[string]any{"available": on}})
		}
	}
}

// pagesOff is htmlOff for this plugin.
func (in *instance) pagesOff() string {
	switch {
	case !in.b.manifest.Permissions.HTML:
		return "permissions.html is not set"
	case !in.b.manifest.Permissions.UI:
		return "permissions.ui is not set"
	case in.dry:
		return "the plugin is only being checked"
	}
	return in.host.htmlOff()
}

func (in *instance) apiHTML(*lua.Call) ([]lua.Value, error) {
	if why := in.pagesOff(); why != "" {
		return []lua.Value{false, why}, nil
	}
	return []lua.Value{true}, nil
}

func (in *instance) apiPost(c *lua.Call) ([]lua.Value, error) {
	id, err := c.String(0)
	if err != nil {
		return nil, err
	}
	if !in.b.manifest.Permissions.HTML {
		return nil, fmt.Errorf("%w: permissions.html is not set", errDenied)
	}
	data, err := in.codec.encode(c.Arg(1), maxPageMessage)
	if err != nil {
		return nil, err
	}
	if len(data) > maxPageMessage {
		return nil, fmt.Errorf("the message is larger than %d MB", maxPageMessage>>20)
	}
	if in.dry {
		return nil, nil
	}
	if err := in.posts.wait(c.Context(), len(data)); err != nil {
		return nil, err
	}
	in.viewMu.Lock()
	defer in.viewMu.Unlock()
	// The user may have closed the page a moment ago: that isn't the plugin's mistake.
	if in.viewID == id && in.viewHTML && !in.stopped {
		in.host.stage.PostToView(in.id, id, string(data))
	}
	return nil, nil
}

// closePage closes the plugin's view if it is an HTML page, and tells the plugin.
func (in *instance) closePage() {
	in.viewMu.Lock()
	id := in.viewID
	page := in.viewHTML && id != ""
	in.viewMu.Unlock()
	if page {
		in.closeView(id)
		in.queue(event{name: "view", fields: map[string]any{"view": id, "kind": string(core.ViewClosed)}})
	}
}

// pageMessage queues what a page sent. It runs on the UI thread, so nothing is decoded here.
func (in *instance) pageMessage(ev core.ViewEvent) {
	n := len(ev.Data)
	in.pageMu.Lock()
	fits := n <= maxPageMessage && in.pageCount < maxPagePending && in.pageBytes+n <= maxPageBytes
	if fits {
		in.pageCount++
		in.pageBytes += n
	}
	in.pageMu.Unlock()
	if !fits {
		in.dropped("a page message was too large, or the plugin can't keep up")
		return
	}
	done := func() {
		in.pageMu.Lock()
		in.pageCount--
		in.pageBytes -= n
		in.pageMu.Unlock()
	}
	if !in.queue(event{
		name: "view", fields: map[string]any{"view": ev.View, "kind": string(ev.Kind)},
		data: ev.Data, page: true, mayAsk: true, done: done,
	}) {
		done()
	}
}

// dropped logs a loss at most every ten seconds.
func (in *instance) dropped(what string) {
	now := time.Now().UnixNano()
	last := in.lastDrop.Load()
	if now-last > int64(10*time.Second) && in.lastDrop.CompareAndSwap(last, now) {
		in.log.Warn("plugin event dropped", "why", what)
	}
}

// pace slows a plugin down to what the UI can take, instead of failing.
type pace struct {
	perSecond, bytesPerSecond int
	start                     time.Time
	count, bytes              int
}

func (p *pace) wait(ctx context.Context, n int) error {
	now := time.Now()
	if now.Sub(p.start) >= time.Second {
		p.start, p.count, p.bytes = now, 0, 0
	}
	if p.count >= p.perSecond || p.bytes+n > p.bytesPerSecond && p.count > 0 {
		if err := sleep(ctx, p.start.Add(time.Second).Sub(now)); err != nil {
			return err
		}
		p.start, p.count, p.bytes = time.Now(), 0, 0
	}
	p.count++
	p.bytes += n
	return nil
}

// parsePage reads the html and assets of a view.
func parsePage(files *fileAccess, v *core.View, html, assets string) error {
	switch {
	case len(html) > maxHTML:
		return fmt.Errorf("html is larger than %d MB", maxHTML>>20)
	case !utf8.ValidString(html):
		return errors.New("html isn't valid UTF-8 text")
	}
	v.HTML = html
	if assets == "" {
		return nil
	}
	dir, err := files.ownFolder(assets)
	if err != nil {
		return fmt.Errorf("assets: %w", err)
	}
	v.Assets = dir
	return nil
}

// ownFolder finds a folder in the plugin or its data folder. A relative path is looked for in
// that order.
func (a *fileAccess) ownFolder(p string) (string, error) {
	p = filepath.FromSlash(p)
	for _, base := range []string{a.pluginDir, a.dataDir} {
		full := p
		if !filepath.IsAbs(p) {
			full = filepath.Join(base, p)
		}
		if base == "" || !inside(base, full) {
			continue
		}
		root, err := os.OpenRoot(base)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, full)
		if err == nil {
			info, serr := root.Stat(rel)
			if serr == nil && info.IsDir() {
				root.Close()
				return realPath(full), nil
			}
		}
		root.Close()
	}
	return "", fmt.Errorf("%s isn't a folder inside the plugin or its data folder", p)
}

// loadsNetwork finds what a page would fetch from the internet, which it can't.
var loadsNetwork = regexp.MustCompile(`(?i)(?:\b(?:src|href|action|poster)\s*=\s*\\?["']?\s*|url\(\s*["']?|@import\s+["']|\bfrom\s+["']|\bimport\s*\(?\s*["']|\bfetch\s*\(\s*["'` + "`" + `])(?:https?:)?//[a-z0-9]|\bnew\s+(?:WebSocket|EventSource)\s*\(`)

// warnings are about things that load fine and then don't work.
func (b *bundle) warnings() []string {
	var out []string
	p := &b.manifest.Permissions
	if p.HTML && !p.UI {
		out = append(out, "permissions.html needs permissions.ui too: without it no page can be shown")
	}
	for _, name := range b.names() {
		ext := strings.ToLower(path.Ext(name))
		page := slices.Contains([]string{".html", ".htm", ".css", ".js", ".mjs", ".svg"}, ext)
		if !page && (ext != ".lua" || !p.HTML) {
			continue
		}
		if page && !p.HTML && ext != ".svg" {
			out = append(out, name+" looks like part of a page, but permissions.html is not set")
			continue
		}
		data := b.files[name]
		if at := loadsNetwork.FindIndex(data); at != nil {
			line := 1 + bytes.Count(data[:at[0]], []byte("\n"))
			out = append(out, fmt.Sprintf("%s:%d: %s: pages have no network; put the file in the plugin, or let the plugin fetch it with fazai.http",
				name, line, cleanLine(string(data[at[0]:min(at[1]+40, len(data))]), 80)))
		}
	}
	return out
}
