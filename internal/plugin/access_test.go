package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// anyProgram is one that does nothing.
var anyProgram = map[bool]string{false: "true", true: "hostname"}[runtime.GOOS == "windows"]

// prober has a tool that tries every way to a file of a folder and says which ones work.
var prober = strings.Replace(proberCode, "PROGRAM", anyProgram, 1)

const proberCode = `
fazai.tool { name = "probe", description = "d", params = { p = { type = "string" }, name = { type = "string" } }, run = function(a)
  local dir, file = a.p, a.p .. "/" .. (a.name or "a.png")
  if a.name == "" then file = a.p end
  local out = {}
  local function try(what, f, ...)
    local ok, r = pcall(f, ...)
    if ok and r ~= nil and r ~= false then out[#out + 1] = what end
  end
  try("list", fazai.list, dir)
  try("read", fazai.read, file)
  try("stat", fazai.stat, file)
  try("exists", fazai.exists, file)
  try("show", function() return #fazai.show { items = { { kind = "image", path = file } } } == 0 end)
  try("run", fazai.run, { "PROGRAM" }, { cwd = dir })
  try("write", function() fazai.write(dir .. "/new.txt", "x") return true end)
  try("edit", function() fazai.edit(dir .. "/new.txt", "x", "y") return true end)
  try("remove", function() fazai.remove(dir .. "/new.txt") return true end)
  return table.concat(out, " ")
end }
fazai.tool { name = "image", description = "d", params = { p = { type = "string" } }, run = function(a) return { image = a.p } end }
fazai.tool { name = "open", description = "d", params = { p = { type = "string" } }, run = function(a) return fazai.call("open_file", { path = a.p }) end }
fazai.tool { name = "names", description = "d", params = { p = { type = "string" } }, run = function(a)
  local out = {}
  for _, f in ipairs(fazai.list(a.p)) do out[#out + 1] = f.name end
  return table.concat(out, " ")
end }`

const (
	readWays  = "list read stat exists show run"
	writeWays = readWays + " write edit remove"
	png1      = "\x89PNG\r\n\x1a\n"
)

type probed struct{ *rig }

// newProbe installs prober with these permissions and settings, and turns it on.
func newProbe(t *testing.T, permissions, settings string) probed {
	t.Helper()
	r := probed{newRig(t, func(o *Options) {
		// Whether it may start in the folder is the question; TestCommands starts programs.
		o.RunProcess = func(context.Context, tools.Cmd) (tools.CmdResult, error) { return tools.CmdResult{}, nil }
	}).start()}
	r.put(withSettings("p-p", "1", permissions, settings), prober)
	r.on("p-p")
	return r
}

func (r probed) ways(path, want string, name ...string) {
	r.t.Helper()
	args := `{"p":` + inJSON(path) + `}`
	if len(name) > 0 {
		args = `{"p":` + inJSON(path) + `,"name":"` + name[0] + `"}`
	}
	ctx := tools.WithInvoker(r.t.Context(), openAnything)
	got, err := r.call(ctx, "p_p_probe", args)
	if got == "Done." {
		got = ""
	}
	if err != nil || got != want {
		r.t.Errorf("%s: %q %v, want %q", path, got, err, want)
	}
	// The result's picture is read by other code. This one is no real PNG: that is said after reading it.
	file := path + "/a.png"
	if len(name) > 0 {
		file = path
	}
	_, err = r.call(ctx, "p_p_image", `{"p":`+inJSON(file)+`}`)
	if read := err != nil && strings.Contains(err.Error(), "can't be read as a picture"); read != strings.Contains(want, "read") && len(name) == 0 {
		r.t.Errorf("%s as a result: %v", path, err)
	}
}

// opens tries open_file, which needs no folder but may not go around one that is off.
func (r probed) opens(path string, want bool) {
	r.t.Helper()
	_, err := r.call(tools.WithInvoker(r.t.Context(), openAnything), "p_p_open", `{"p":`+inJSON(path)+`}`)
	if (err == nil) != want {
		r.t.Errorf("opening %s: %v", path, err)
	}
}

func (r probed) names(path, want string) {
	r.t.Helper()
	if got, err := r.call(r.t.Context(), "p_p_names", `{"p":`+inJSON(path)+`}`); got != want {
		r.t.Errorf("%s has %q %v, want %q", path, got, err, want)
	}
}

func (r probed) folder(path string, on, write bool) {
	r.t.Helper()
	if err := r.SetFolder("p-p", path, on, write); err != nil {
		r.t.Fatal(err)
	}
}

func (r probed) set(key string, value any) {
	r.t.Helper()
	if err := r.SetSetting("p-p", key, value); err != nil {
		r.t.Fatal(err)
	}
}

func (r probed) may() string { return strings.Join(r.get("p-p").Permissions, "\n") }

// mayUse is may without where the folders lead.
func (r probed) mayUse() string {
	return regexp.MustCompile(` \(which leads to .*?\)`).ReplaceAllString(r.may(), "")
}

var probePermissions = `"commands":["` + anyProgram + `"],"ui":true,"tools":["open_file"]`

func TestSwitchedOffFolder(t *testing.T) {
	r := newProbe(t, `{"read":["~/Pictures","~/Work","~/Alias"],"write":["~/Out"],`+probePermissions+`}`, "")
	h := r.home
	for _, d := range []string{"Pictures", "Pictures/in", "Pictures/kept", "Work", "Work/a", "Out"} {
		writeFile(t, h+"/"+d+"/a.png", png1)
	}
	link(t, h+"/Pictures", h+"/Alias")
	r.folder("~/Alias", true, false) // it leads somewhere else than when there was nothing
	link(t, "a", h+"/Work/link")
	link(t, "a/a.png", h+"/Work/one.png")
	in := r.current("p-p").in

	r.ways("~/Pictures", readWays)
	r.ways("~/Alias/in", readWays)
	r.ways("~/Out", writeWays)
	r.names("~/Work", "a a.png link one.png")

	r.folder("~/Pictures", false, false)
	r.folder("~/Out", false, false)
	r.ways("~/Pictures", "")
	r.ways("~/Pictures/in", "")
	r.ways(h+"/Pictures/../Pictures/in", "")
	r.ways("~/Alias", "") // the same folder by another name
	r.ways("~/Alias/in", "")
	r.ways("~/Out", "")
	r.ways("~/Work", readWays)
	r.opens("~/Pictures/a.png", false)
	r.opens("~/Alias/a.png", false)
	r.opens("~/Work/a.png", true)
	if err := r.SetFolder("p-p", h+"/Work/a", false, false); err == nil || !strings.Contains(err.Error(), "isn't one of the folders") {
		t.Errorf("%v", err)
	}
	if r.current("p-p").in != in {
		t.Error("it was loaded again")
	}
	i := r.get("p-p")
	want := []core.PluginFolder{{Path: own("~/Pictures")}, {Path: own("~/Work"), On: true}, {Path: own("~/Alias"), On: true}, {Path: own("~/Out"), Write: true}}
	if !reflect.DeepEqual(i.Folders, want) || !i.TakesFolders {
		t.Errorf("%+v", i.Folders)
	}
	if s := r.mayUse(); strings.Contains(s, "Pictures") || strings.Contains(s, "Out") || !strings.Contains(s, own("Read files in:\n   ~/Alias\n   ~/Work\n")) {
		t.Errorf("%s", s)
	}

	// What the user names inside it counts, and the rest of it stays off.
	r.folder("~/Pictures/kept", true, false)
	r.ways("~/Pictures/kept", readWays)
	r.opens("~/Pictures/kept/a.png", true)
	r.ways("~/Pictures/in", "")
	r.folder("~/Pictures/kept", false, false)
	r.ways("~/Pictures/kept", "")

	// On again, only for reading, and as it asks for.
	r.folder("~/Out", true, false)
	r.ways("~/Out", readWays)
	if f := r.get("p-p").Folders; !reflect.DeepEqual(f[3], core.PluginFolder{Path: own("~/Out"), On: true}) || len(f) != 4 {
		t.Errorf("%+v", f)
	}
	r.folder("~/Out", true, true)
	r.ways("~/Out", writeWays)
	r.folder(h+"/Pictures", true, false)
	r.ways("~/Pictures", readWays)

	// Off outlives being off, an update and a restart, and turning on doesn't undo it.
	r.folder("~/Pictures", false, false)
	if err := r.SetEnabled("p-p", false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.mayUse(), "Pictures") {
		t.Errorf("%s", r.may())
	}
	r.on("p-p")
	r.ways("~/Pictures", "")
	if res := r.put(withSettings("p-p", "2", `{"read":["~/Pictures","~/Work","~/Alias"],"write":["~/Out"],`+probePermissions+`}`, ""), prober); !res.Kept {
		t.Error("the same permissions turned it off")
	}
	r.ways("~/Pictures", "")
	// Nor can a new version get in by asking for part of it. It asks, since that is new.
	if res := r.put(withSettings("p-p", "3", `{"read":["~/Pictures/in","~/Work"],`+probePermissions+`}`, ""), prober); res.Kept {
		t.Error("a new folder was taken without asking")
	}
	r.on("p-p")
	r.ways("~/Pictures/in", "")
	if f := r.get("p-p").Folders; f[0].On || strings.Contains(r.may(), "Pictures") {
		t.Errorf("%+v %s", f, r.may())
	}
	r.folder("~/Pictures/in", true, false)
	r.ways("~/Pictures/in", readWays)
	if f := r.get("p-p").Folders; len(f) != 2 || !f[0].On || f[0].Added {
		t.Errorf("%+v", f)
	}
	r.ways("~/Pictures/kept", "")
	if err := r.Remove("p-p"); err != nil {
		t.Fatal(err)
	}
	r.put(withSettings("p-p", "1", `{"read":["~/Pictures"],`+probePermissions+`}`, ""), prober)
	r.on("p-p")
	r.ways("~/Pictures", readWays)
}

// A folder inside one that stays on: left out of lists, and no link leads into it.
func TestSwitchedOffInside(t *testing.T) {
	r := newProbe(t, `{"write":["~/Work","~/Work/a"],`+probePermissions+`}`, "")
	h := r.home
	writeFile(t, h+"/Work/a.png", png1)
	writeFile(t, h+"/Work/a/a.png", png1)
	link(t, "a", h+"/Work/link")
	link(t, "a/a.png", h+"/Work/one.png")
	link(t, "a/new.png", h+"/Work/dangling")
	r.folder("~/Work/a", false, false)
	r.ways("~/Work/a", "")
	r.ways("~/Work/link", "")
	r.ways("~/Work", writeWays)
	r.names("~/Work", "a.png")
	if s := r.may(); !strings.Contains(s, own("delete files in ~/Work\n")) || !strings.Contains(s, own("But nothing in ~/Work/a, which you switched off")) {
		t.Errorf("%s", s)
	}
	for _, p := range []string{"one.png", "dangling", "link/x"} {
		_, err := r.current("p-p").in.files.writeFile("~/Work/"+p, func(w io.Writer) error { _, err := w.Write([]byte("x")); return err })
		if err == nil || !strings.Contains(err.Error(), "switched off") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if e, _ := os.ReadDir(h + "/Work/a"); len(e) != 1 {
		t.Errorf("%v", e)
	}
	// The user's own folder around it doesn't open it either.
	r.folder("~/Work", true, false)
	r.ways("~/Work/a", "")
}

// A download under way stops when the folder is taken away, and leaves nothing.
func TestSwitchedOffDuringWrite(t *testing.T) {
	r := newProbe(t, `{"write":["~/Out"],`+probePermissions+`}`, `{"key":"to","type":"paths","label":"To","access":"write","default":["~/To"]}`)
	for _, c := range []struct {
		dir  string
		take func()
	}{
		{"~/Out", func() { r.folder("~/Out", false, false) }},
		{"~/To", func() { r.set("to", []string{}) }},
	} {
		files := r.current("p-p").in.files
		writeFile(t, files.expand(c.dir)+"/old", "old")
		for _, more := range []bool{true, false} { // it is noticed at the next piece, and at the end
			r.set("to", nil)
			r.folder("~/Out", true, true)
			var werr error
			_, err := files.writeFile(c.dir+"/clip", func(w io.Writer) error {
				if _, err := w.Write([]byte("start")); err != nil {
					t.Error(err)
				}
				c.take()
				if more {
					_, werr = w.Write([]byte("more"))
				}
				return werr
			})
			if err == nil || !strings.Contains(err.Error(), "not allowed") || more && werr == nil {
				t.Errorf("%s: %v %v", c.dir, err, werr)
			}
			if e, _ := os.ReadDir(files.expand(c.dir)); len(e) != 1 {
				t.Errorf("%s has %v", c.dir, e)
			}
		}
	}
}

// fazai.allow for a folder that is switched off asks, and a yes switches it back on.
func TestAllowSwitchedOff(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	c.add("pics", `{"read":["~/Pictures"],"write":["~/Out"]}`, pictures+writer)
	writeFile(t, c.home+"/Pictures/a.txt", "hello")
	writeFile(t, c.home+"/Out/a.txt", "out")
	off := func(p string) {
		t.Helper()
		if err := c.SetFolder("pics", p, false, false); err != nil {
			t.Fatal(err)
		}
	}
	off("~/Pictures")
	if got, asked := c.say("look ~/Pictures", false); got != "false refused" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	if got, _ := c.say("peek ~/Pictures", true); got != "false" {
		t.Errorf("%q", got)
	}
	if got, asked := c.say("open ~/Pictures", true); got != "read hello" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	if f := c.get("pics").Folders; len(f) != 2 || !f[0].On || f[0].Added {
		t.Errorf("%+v", f)
	}
	off("~/Out")
	if got, asked := c.say("open ~/Out", true); got != "read out" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	if got, _ := c.say("put ~/Out/b.txt", true); got == "put" { // the question was about reading
		t.Error("a yes to reading let it write")
	}
	if got, asked := c.say("allow ~/Out", true); got != "true nil" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	if got, _ := c.say("put ~/Out/b.txt", true); got != "put" {
		t.Errorf("%q", got)
	}
}

const albums = `{"key":"albums","type":"paths","label":"Albums","access":"read","default":["~/Pictures","~/Later"]}`

func TestPathsSetting(t *testing.T) {
	r := newProbe(t, `{`+probePermissions+`}`, albums+`,
{"key":"out","type":"paths","label":"Out","access":"write"},
{"key":"one","type":"paths","label":"One","files":true},
{"key":"both","type":"paths","label":"Both","files":true,"access":"write"},
{"key":"words","type":"paths","label":"Words","access":"none"}`)
	h := r.home
	for _, d := range []string{"Pictures", "Pictures/in", "Art", "Else", "Single"} {
		writeFile(t, h+"/"+d+"/a.png", png1)
		writeFile(t, h+"/"+d+"/b.png", png1)
	}
	if s := r.may(); !strings.Contains(s, own("Read files in ~/Pictures, ~/Later")) {
		t.Errorf("%s", s)
	}
	if i := r.get("p-p"); len(i.Folders) != 0 || i.TakesFolders {
		t.Errorf("%+v", i)
	}
	r.ways("~/Pictures/in", readWays)
	r.ways("~/Art", "")
	r.set("albums", []string{"~/Pictures", "~/Later", h + "/Art", "~/Art"})
	if v := r.get("p-p").value("albums"); !reflect.DeepEqual(v, []string{own("~/Pictures"), own("~/Later"), own("~/Art")}) {
		t.Errorf("%v", v)
	}
	r.ways("~/Art", readWays)
	if s := r.may(); !strings.Contains(s, own("Read files in ~/Pictures, ~/Later\n")) || !strings.Contains(s, own("Read files in ~/Art, which you allowed")) {
		t.Errorf("%s", s)
	}
	r.set("albums", []string{"~/Art"})
	r.ways("~/Pictures", "")
	r.ways("~/Pictures/in", "")
	if s := r.may(); !strings.Contains(s, own("Read files in ~/Pictures, ~/Later, once you set “Albums” back to its default")) {
		t.Errorf("%s", s)
	}
	r.set("albums", []string{"~/Art", "~/Later"}) // a default comes back also when it isn't there yet
	r.set("out", []string{"~/Art"})
	r.ways("~/Art", writeWays)
	r.set("out", []string{})
	r.ways("~/Art", readWays)
	r.set("words", []string{"~/Else"})
	r.ways("~/Else", "")

	// One file is that file, by its name only, and nothing next to it.
	r.set("one", []string{"~/Single/a.png"})
	r.ways("~/Single", "read stat exists show")
	r.ways("~/Single", "", "b.png")
	r.ways("~/Single/a.png", "", "x")
	if s := r.may(); !strings.Contains(s, own("Read only these files: ~/Single/a.png, which you allowed")) {
		t.Errorf("%s", s)
	}
	files := r.current("p-p").in.files
	put := func(p string) error {
		_, err := files.writeFile(p, func(w io.Writer) error { _, err := w.Write([]byte(png1)); return err })
		return err
	}
	if put("~/Single/a.png") == nil {
		t.Error("reading let it write")
	}
	r.set("both", []string{"~/Single/a.png"})
	if err := put("~/Single/a.png"); err != nil {
		t.Error(err)
	}
	if put("~/Single/b.png") == nil || files.remove("~/Single/b.png") == nil {
		t.Error("the file next to it is open")
	}
	os.Remove(h + "/Single/a.png")
	r.ways("~/Single", "")
	if v := r.get("p-p").value("one"); !reflect.DeepEqual(v, []string{own("~/Single/a.png")}) {
		t.Errorf("gone from the list: %v", v)
	}
	if put("~/Single/a.png") == nil {
		t.Error("it made a file that was gone")
	}
	link(t, "b.png", h+"/Single/a.png")
	r.ways("~/Single", "")
	os.Remove(h + "/Single/a.png")
	writeFile(t, h+"/Single/a.png/a.png", png1) // now a folder
	r.ways("~/Single/a.png", "")
	r.names("~/Single/a.png", "")

	// Checked as SetFolder does, all or nothing.
	os.MkdirAll(h+"/.ssh", 0o700)
	link(t, h+"/.ssh", h+"/keys")
	for _, bad := range []string{"~/.ssh", "~/keys", h, "/", systemPlace, r.state, "~/nope", "~/Pictures/a.png", "rel", ""} {
		err := r.SetSetting("p-p", "albums", []string{"~/Else", bad})
		if err == nil || !strings.Contains(err.Error(), "Albums") || !strings.Contains(err.Error(), path.Base(filepath.ToSlash(bad))) && bad != "" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	r.ways("~/Else", "")
	if err := r.SetSetting("p-p", "one", []string{"~/Art"}); err == nil || !strings.Contains(err.Error(), "isn't a file") {
		t.Errorf("%v", err)
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("~/m%d", i)
	}
	if err := r.SetSetting("p-p", "words", many); err == nil || !strings.Contains(err.Error(), "50 paths") {
		t.Errorf("%v", err)
	}

	// The place has to be the same still.
	r.set("albums", []string{"~/Art"})
	os.Rename(h+"/Art", h+"/Old")
	r.ways("~/Art", "")
	link(t, h+"/Else", h+"/Art")
	r.ways("~/Art", "")
	r.set("albums", []string{"~/Art", "~/Pictures"}) // staying in the list agrees to nothing
	r.ways("~/Art", "")
}

// A default is followed like a folder of permissions, but a file stays one file.
func TestDefaultFiles(t *testing.T) {
	r := newProbe(t, `{`+probePermissions+`}`, `{"key":"one","type":"paths","label":"One","files":true,"access":"write","default":["~/Notes/a.png"]}`)
	if s := r.may(); !strings.Contains(s, own("Read, change and delete only these files: ~/Notes/a.png")) {
		t.Errorf("%s", s)
	}
	files := r.current("p-p").in.files
	if _, err := files.writeFile("~/Notes/a.png", func(w io.Writer) error { _, err := io.WriteString(w, png1); return err }); err != nil {
		t.Error(err)
	}
	r.ways("~/Notes", "read stat exists show")
	os.Remove(r.home + "/Notes/a.png")
	writeFile(t, r.home+"/Notes/a.png/a.png", png1)
	if _, err := files.list("~/Notes/a.png"); err == nil || !strings.Contains(err.Error(), "isn't a file any more") {
		t.Errorf("%v", err)
	}
}

// One place says it, and taking a path out of the list takes it away whichever way it came.
func TestPathsAndFolders(t *testing.T) {
	r := newProbe(t, `{"read":["~/Work"],`+probePermissions+`}`, albums)
	for _, d := range []string{"Pictures", "Work", "Art"} {
		writeFile(t, r.home+"/"+d+"/a.png", png1)
	}
	shown := func(want ...string) {
		t.Helper()
		var got []string
		for _, f := range r.get("p-p").Folders {
			got = append(got, f.Path)
		}
		for i := range want {
			want[i] = own(want[i])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
	r.folder("~/Art", true, true)
	shown("~/Work", "~/Art")
	r.set("albums", []string{"~/Art", "~/Work"})
	shown()
	r.ways("~/Art", writeWays) // the list doesn't take back what was more
	if err := r.SetFolder("p-p", "~/Art", false, false); err == nil || !strings.Contains(err.Error(), "one of the settings") {
		t.Errorf("%v", err)
	}
	r.set("albums", []string{})
	r.ways("~/Art", "")
	r.ways("~/Work", "")
	shown("~/Work")
	r.folder("~/Art", true, false)
	r.set("albums", []string{"~/Art"})
	if n := len(r.choices("p-p").folders); n != 0 {
		t.Errorf("kept twice: %d", n)
	}
	// Adding one that is there already does nothing; the default isn't granted back by a list.
	r.folder("~/Art", true, false)
	shown("~/Work")
	r.ways("~/Pictures", "")
	r.set("albums", nil)
	r.ways("~/Pictures", readWays)
	r.ways("~/Art", "")
}

// A list never reaches further than what the user saw.
func TestPathsAcrossUpdates(t *testing.T) {
	r := newProbe(t, `{`+probePermissions+`}`, albums)
	for _, d := range []string{"Pictures", "Art", "New"} {
		writeFile(t, r.home+"/"+d+"/a.png", png1)
	}
	update := func(settings string, kept bool) {
		t.Helper()
		if res := r.put(withSettings("p-p", "2", `{`+probePermissions+`}`, settings), prober); res.Kept != kept {
			t.Errorf("%s: kept %v", settings, res.Kept)
		}
	}
	replace := func(old, new string) string { return strings.Replace(albums, old, new, 1) }
	update(replace(`"Albums"`, `"Folders"`), true)
	update(replace(`,"~/Later"`, ``), true) // less
	update(replace(`"~/Later"`, `"~/New"`), false)
	if i := r.get("p-p"); i.Enabled || !strings.Contains(r.may(), own("~/New")) {
		t.Errorf("%v %s", i.Enabled, r.may())
	}
	r.on("p-p")
	r.set("albums", []string{"~/Art"})
	// New defaults are asked about also while the user has a list of their own: a reset would use them.
	update(replace(`"~/Later"`, `"~/New","~/More"`), false)
	if s := r.may(); !strings.Contains(s, own("~/Pictures, ~/New, ~/More, once you set")) {
		t.Errorf("%s", s)
	}
	r.on("p-p")
	// More access for the user's own entries is asked about too, in words.
	empty := `{"key":"albums","type":"paths","label":"Albums","access":"%","default":[]}`
	update(strings.Replace(empty, "%", "read", 1), true)
	r.ways("~/Art", readWays)
	link(t, r.home+"/Art", r.home+"/Swap")
	r.set("albums", []string{"~/Art", "~/Swap"})
	r.ways("~/Swap", readWays)
	update(strings.Replace(empty, "%", "write", 1), false)
	if s := r.may(); !strings.Contains(s, own("Read, change and delete files in these folders, which you allowed:\n   ~/Swap (which leads to ~/Art)\n   ~/Art")) {
		t.Errorf("%s", s)
	}
	os.Remove(r.home + "/Swap")
	link(t, r.home+"/New", r.home+"/Swap")
	r.on("p-p")
	r.ways("~/Art", writeWays)
	r.ways("~/Swap", "") // it isn't where it was, and the words didn't say so
	// Less is no question, and doesn't come back by itself.
	update(strings.Replace(empty, "%", "none", 1), true)
	r.ways("~/Art", "")
	r.set("albums", []string{"~/New"}) // agreed to as a word only
	update(strings.Replace(empty, "%", "read", 1), false)
	r.on("p-p")
	r.ways("~/New", readWays)

	// A file that becomes a folder isn't one the user agreed to.
	file := `{"key":"file","type":"paths","label":"File","files":true}`
	update(file, true)
	r.set("file", []string{"~/New/a.png"})
	update(strings.Replace(file, `,"files":true`, ``, 1), false)
	r.on("p-p")
	os.Remove(r.home + "/New/a.png")
	writeFile(t, r.home+"/New/a.png/a.png", png1)
	r.ways("~/New/a.png", "")
}

// The plugins that come with fazai aren't asked about after an update, so their lists stay as they were.
func TestBuiltInListStaysNarrow(t *testing.T) {
	set := func(access string) string {
		return withSettings("own", "1", "{}", strings.Replace(albums, `"read"`, `"`+access+`"`, 1))
	}
	fsys := builtin("own", "", prober)
	fsys["own/plugin.json"].Data = []byte(set("read"))
	r := newRig(t, func(o *Options) { o.BuiltIn = fsys }).start()
	writeFile(t, r.home+"/Art/a.png", png1)
	if err := r.SetSetting("own", "albums", []string{"~/Art"}); err != nil {
		t.Fatal(err)
	}
	fsys["own/plugin.json"].Data = []byte(set("write"))
	if err := r.refresh("own", "x"); err != nil {
		t.Fatal(err)
	}
	i := r.get("own")
	if i.Error != "" || !strings.Contains(strings.Join(i.Permissions, "\n"), own("Read files in ~/Art, which you allowed")) {
		t.Errorf("%+v", i)
	}
	files := r.current("own").in.files
	if _, err := files.find("~/Art/x", true); err == nil {
		t.Error("it may write")
	}
	if _, err := files.find("~/Art/x", false); err != nil {
		t.Error(err)
	}
	// Nor does a file become a folder.
	fsys["own/plugin.json"].Data = []byte(strings.Replace(set("read"), `"access"`, `"files":true,"access"`, 1))
	if err := r.refresh("own", "x"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetSetting("own", "albums", []string{"~/Art/a.png"}); err != nil {
		t.Fatal(err)
	}
	fsys["own/plugin.json"].Data = []byte(set("read"))
	if err := r.refresh("own", "x"); err != nil {
		t.Fatal(err)
	}
	os.Remove(r.home + "/Art/a.png")
	writeFile(t, r.home+"/Art/a.png/a.png", png1)
	if _, err := r.current("own").in.files.find("~/Art/a.png/a.png", false); err == nil {
		t.Error("what was agreed to as a file is open as a folder")
	}
}

// A folder that is off isn't made by writing to it either.
func TestSwitchedOffMissing(t *testing.T) {
	r := newProbe(t, `{"write":["~/New","~/Work","~/Work/new"],`+probePermissions+`}`, "")
	writeFile(t, r.home+"/Work/a.png", png1)
	r.folder("~/New", false, false)
	r.folder("~/Work/new", false, false)
	r.ways("~/New", "")
	r.ways("~/Work/new", "")
	for _, p := range []string{"/New", "/Work/new"} {
		if _, err := os.Stat(r.home + p); err == nil {
			t.Errorf("%s was made", p)
		}
	}
	// The user's own folder around one that is off doesn't open it, and one inside does.
	if g := (&access{off: []string{"/w/new"}}); g.blocked(&grant{path: "/w", user: true}, "/w/new/x") == "" || g.blocked(&grant{path: "/w/new/x", user: true}, "/w/new/x") != "" {
		t.Error("the closest choice doesn't decide")
	}
}

// Editing a linked plugin is an update too.
func TestLinkedListAsksAgain(t *testing.T) {
	r := newRig(t).start()
	dir := t.TempDir()
	set := func(access string) {
		writeFile(t, dir+"/plugin.json", withSettings("p-p", "1", "{}", `{"key":"a","type":"paths","label":"A","access":"`+access+`"}`))
	}
	set("read")
	writeFile(t, dir+"/main.lua", prober)
	if _, err := r.Install(dir, true); err != nil {
		t.Fatal(err)
	}
	r.on("p-p")
	os.MkdirAll(r.home+"/Art", 0o755)
	if err := r.SetSetting("p-p", "a", []string{"~/Art"}); err != nil {
		t.Fatal(err)
	}
	set("write")
	if err := r.refresh("p-p", "its files"); err != nil {
		t.Fatal(err)
	}
	if i := r.get("p-p"); !strings.Contains(i.Error, "asks for more") || !strings.Contains(strings.Join(i.Permissions, "\n"), own("delete files in ~/Art")) {
		t.Errorf("%+v", i)
	}
	r.on("p-p")
}

// The rule about programs also counts for lists, and for a folder that is off for now.
func TestListIsNotRun(t *testing.T) {
	r := newProbe(t, `{"commands":["helper"]}`, `{"key":"out","type":"paths","label":"Out","access":"write"}`)
	p := r.current("p-p").in.runner
	writeFile(t, r.home+"/Work/helper", "x")
	if err := p.checkProgram("helper", r.home+"/Work/helper"); err != nil {
		t.Fatal(err)
	}
	r.set("out", []string{"~/Work"})
	if err := p.checkProgram("helper", r.home+"/Work/helper"); err == nil {
		t.Error("it may run what it can write")
	}
	os.MkdirAll(r.home+"/.local/bin", 0o755)
	if err := r.SetSetting("p-p", "out", []string{"~/.local/bin"}); err == nil {
		t.Error("a folder of programs")
	}
}

func openAnything(context.Context, string, json.RawMessage) (mcp.CallResult, error) {
	return textResult("Opened", false), nil
}

// What isn't on this computer is said, for the page to fold away, and only as long as it is so.
func TestMissingPaths(t *testing.T) {
	r := newProbe(t, `{`+probePermissions+`}`, albums)
	missing := func() []string { return r.get("p-p").Settings[0].Missing }
	writeFile(t, r.home+"/Pictures/a.png", png1)
	if got := missing(); !reflect.DeepEqual(got, []string{own("~/Later")}) {
		t.Errorf("missing %q", got)
	}
	writeFile(t, r.home+"/Later/a.png", png1)
	if got := missing(); len(got) != 0 {
		t.Errorf("missing %q after it came", got)
	}
	r.ways("~/Later", readWays)
	err := r.SetSetting("p-p", "albums", []string{"~/.ssh"})
	if err == nil || strings.Contains(err.Error(), r.home) || !strings.Contains(err.Error(), own("~/.ssh is where")) {
		t.Errorf("%v", err)
	}
}
