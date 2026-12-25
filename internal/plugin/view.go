package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"regexp"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
)

const (
	maxViewItems = 500 // nested ones too
	maxViewDepth = 6
	maxPreload   = 4
	maxViewText  = 256 << 10
)

var viewID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// viewParser checks a view table. Pictures are checked against the plugin's permissions here, and
// the UI gets their real path. Errors name the item, as items[2].items[1].
type viewParser struct {
	files *fileAccess
	items int
	bytes int
	// problems are the pictures that can't be shown, each with its place and reason.
	problems []string
}

func parseView(files *fileAccess, plugin string, t *lua.Table) (core.View, []string, error) {
	p := &viewParser{files: files}
	v, err := p.view(plugin, t)
	return v, p.problems, err
}

func (p *viewParser) view(plugin string, t *lua.Table) (core.View, error) {
	f := &fields{t: t, what: "fazai.show"}
	v := core.View{Plugin: plugin, ID: p.id(f)}
	if v.ID == "" {
		v.ID = "main"
	}
	v.Title, v.Subtitle, v.Hint = p.text(f, "title", false), p.text(f, "subtitle", false), p.text(f, "hint", false)
	v.Mode = core.ViewMode(f.oneOf("mode", "fullscreen", "fullscreen", "window", "panel"))
	v.Layout = core.ViewLayout(f.oneOf("layout", "slides", "slides", "grid", "stack"))
	index := f.number("index", 0)
	items := f.table("items")
	html, assets := f.str("html"), f.str("assets")
	preload := f.table("preload")
	switch {
	case html == "" && assets != "":
		f.fail("assets are for a view with html")
	case html != "" && (items != nil || preload != nil || t.Get("layout") != nil || t.Get("index") != nil):
		f.fail("html takes the place of layout, index and items")
	}
	if err := f.done(); err != nil {
		return v, err
	}
	if html != "" {
		v.Layout = ""
		if err := parsePage(p.files, &v, html, assets); err != nil {
			return v, fmt.Errorf("fazai.show: %w", err)
		}
		return v, nil
	}
	var err error
	if v.Items, err = p.list(items, "items", 1); err != nil {
		return v, err
	}
	if preload != nil {
		paths, err := strList(preload, maxPreload)
		if err != nil {
			return v, fmt.Errorf("preload: %w", err)
		}
		for i, path := range paths {
			if real, _ := p.picture(path, fmt.Sprintf("preload[%d]", i+1)); real != "" {
				v.Preload = append(v.Preload, real)
			}
		}
	}
	if index != math.Trunc(index) || index < 0 || index > float64(len(v.Items)) {
		return v, fmt.Errorf("fazai.show: index must be 1 to %d", len(v.Items))
	}
	v.Index = int(index)
	return v, nil
}

// picture finds a picture's real path, or says why it can't be shown and notes that at its place.
func (p *viewParser) picture(path, at string) (real, why string) {
	denied := p.files.denied
	real, err := viewPicture(p.files, path)
	p.files.denied = denied // a missing picture doesn't make the plugin fail, see dryLoad
	if err == nil {
		return real, ""
	}
	name := cleanLine(filepath.Base(p.files.expand(path)), 100)
	switch {
	case errors.Is(err, errDenied):
		why = name + ": this plugin may not read it"
	case errors.Is(err, fs.ErrNotExist):
		why = name + ": there is no such file"
	default:
		why = name + ": it can't be read as a picture"
	}
	p.problems = append(p.problems, at+": "+cleanLine(err.Error(), 300))
	return "", why
}

func (p *viewParser) id(f *fields) string {
	id := f.str("id")
	if id != "" && !viewID.MatchString(id) {
		f.fail("id must be 1 to 64 letters, digits and _ . : -")
	}
	return id
}

func (p *viewParser) text(f *fields, name string, lines bool) string {
	s := f.str(name)
	if p.bytes += len(s); p.bytes > maxViewText {
		f.fail("the view has more than %d KB of text", maxViewText>>10)
		return ""
	}
	return cleanRunes(s, lines)
}

func (p *viewParser) list(t *lua.Table, at string, depth int) ([]core.ViewItem, error) {
	if t == nil {
		return nil, nil
	}
	n := t.Len()
	for k, _, ok := t.Next(nil); ok; k, _, ok = t.Next(k) {
		if i, isInt := k.(int64); !isInt || i < 1 || i > int64(n) {
			name, _ := textOf(k)
			return nil, fmt.Errorf("%s: must be a list of items, { { kind = … }, … }, and has the key %q", at, clip(name, 40))
		}
	}
	if n > 0 && depth > maxViewDepth {
		return nil, fmt.Errorf("%s: items are nested more than %d deep", at, maxViewDepth)
	}
	if p.items += n; p.items > maxViewItems {
		return nil, fmt.Errorf("%s: the view has more than %d items", at, maxViewItems)
	}
	out := make([]core.ViewItem, 0, n)
	for i := 1; i <= n; i++ {
		where := fmt.Sprintf("%s[%d]", at, i)
		it, ok := t.Get(int64(i)).(*lua.Table)
		if !ok {
			return nil, fmt.Errorf("%s: must be a table, not %s", where, typeName(t.Get(int64(i))))
		}
		item, err := p.item(it, where, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// noText says what to do instead for the kinds whose text would never be drawn.
var noText = map[core.ViewItemKind]string{
	core.ItemImage:    "an image has no text; use title or caption",
	core.ItemProgress: "a progress has no text; use title or caption",
	core.ItemDivider:  "a divider has no text",
	core.ItemRow:      "a row has no text; put a text item in its items",
	core.ItemColumn:   "a column has no text; put a text item in its items",
	core.ItemCard:     "a card has no text; put a text item in its items",
}

func (p *viewParser) item(t *lua.Table, at string, depth int) (core.ViewItem, error) {
	f := &fields{t: t, what: at}
	it := core.ViewItem{Kind: core.ViewItemKind(f.oneOf("kind", "", "image", "heading", "text", "code", "stat",
		"divider", "row", "column", "card", "button", "progress"))}
	if it.Kind == "" {
		f.fail("kind is missing")
	}
	it.ID = p.id(f)
	it.Title, it.Caption, it.Text = p.text(f, "title", false), p.text(f, "caption", true), p.text(f, "text", true)
	it.Tone = f.oneOf("tone", "", "accent", "ok", "warn")
	hasValue := t.Get("value") != nil
	it.Value, it.Weight = f.number("value", 0), f.number("weight", 0)
	path, items := f.str("path"), f.table("items")
	container := it.Kind == core.ItemRow || it.Kind == core.ItemColumn || it.Kind == core.ItemCard
	switch {
	case it.Kind == core.ItemImage && path == "":
		f.fail("an image needs a path")
	case it.Kind != core.ItemImage && path != "":
		f.fail("only an image has a path")
	case it.Text != "" && noText[it.Kind] != "":
		f.fail("%s", noText[it.Kind])
	case it.Kind == core.ItemButton && it.Text == "" && it.Title == "":
		f.fail("a button needs a text")
	case it.Kind == core.ItemButton && it.ID == "":
		f.fail("a button needs an id")
	case items != nil && !container:
		f.fail("only a row, column or card has items")
	case hasValue && it.Kind != core.ItemProgress:
		f.fail("only a progress has a value")
	case math.IsInf(it.Value, 0):
		f.fail("value must be 0 to 1, or -1")
	case math.IsInf(it.Weight, 0) || it.Weight < 0:
		f.fail("weight must be 0 or more")
	}
	if err := f.done(); err != nil {
		return it, err
	}
	it.Value = min(it.Value, 1)
	if it.Kind == core.ItemImage {
		var why string
		if it.Path, why = p.picture(path, at); it.Path == "" {
			// One picture that is gone must not keep the others from the screen.
			return core.ViewItem{Kind: core.ItemText, Tone: "warn", Title: it.Title, Caption: it.Caption, Text: why, Weight: it.Weight}, nil
		}
	}
	var err error
	it.Items, err = p.list(items, at+".items", depth+1)
	return it, err
}
