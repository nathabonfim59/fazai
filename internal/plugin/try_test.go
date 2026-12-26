package plugin

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/tools"
)

func TestTryStudy(t *testing.T) {
	var out bytes.Buffer
	n, err := Try(t.Context(), TryOptions{Path: "testdata/study", Out: &out})
	if err != nil || n != 0 {
		t.Fatalf("%d problems, %v\n%s", n, err, &out)
	}
}

// tryRun runs a script against a plugin made of code.
func tryRun(t *testing.T, permissions, code, script string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	n, err := Try(t.Context(), TryOptions{Path: pluginZip(t, "it", permissions, code), Script: "-", In: strings.NewReader(script), Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), n
}

const tryCode = `
fazai.phrase { match = "click", run = function()
  local ok, e = pcall(fazai.call, "press_keys", { keys = "a" })
  local ok2, e2 = pcall(fazai.call, "wait", { seconds = 1 })
  return tostring(e) .. "|" .. (ok and "ok" or e.kind) .. "|" .. (ok2 and "ok" or e2.kind) end }
fazai.phrase { match = "wrong", run = function() return fazai.call("press_keys", { kees = "a" }) end }
fazai.phrase { match = "boom", run = function() error("it broke") end }
fazai.phrase { match = "agent", run = function() return { ask = "do it" } end }
fazai.phrase { match = "look {path}", run = function(c) return fazai.read(c.path) end }
fazai.phrase { match = "store", run = function() fazai.store.set("n", (fazai.store.get("n") or 0) + 1) return "n is " .. fazai.store.get("n") end }
fazai.phrase { match = "show", run = function() fazai.show { title = "T", layout = "grid", items = {
  { kind = "card", id = "c", title = "Card", items = { { kind = "text", text = "in\nside" } } }, { kind = "button", id = "b", text = "B" } } } end }
fazai.context(function(r) return "you said " .. r end)
fazai.on("view", function(e) fazai.notify(e.kind .. " " .. tostring(e.key or e.item or e.index) .. " " .. tostring(e.columns))
  if e.item == "b" then fazai.ask("store") end if e.key == "x" then error("bad key", 0) end end)
fazai.on("message", function(m) return m.text .. fazai.secret("KEY") end)
fazai.on("turn_done", function(e) fazai.log("done", e.request, e.reply) end)
fazai.tool { name = "pay", description = "d", approval = "always", detail = function() return "Pay 5" end, run = function() return "paid" end }`

func TestTrySteps(t *testing.T) {
	perm := `{"tools":["*"],"ui":true,"ask":true,"secrets":["KEY"],"read":["/usr","~/Docs"]}`
	for _, c := range []struct {
		script   string
		problems int
		want     []string
	}{
		{"say click", 0, []string{`fazai.call: press_keys {"keys":"a"}`, "refused, since the script has no", "|refused|refused"}},
		{"result press_keys pressed\nfails wait too long\nsay click", 0, []string{"pressed|ok|failed"}},
		{"result wait done\nsay click", 1, []string{"refused, like every call after a no", "|refused|refused"}},
		{"say wrong\nexpect no argument", 0, []string{`press_keys has no argument "kees"`}},
		{"say boom", 1, []string{"main.lua:7", "PROBLEM, line 1: the step failed"}},
		{"say boom\nexpect it broke", 0, nil},
		{"say boom\nexpect matched", 1, []string{"PROBLEM"}},
		{"say boom\nsay store\nexpect it broke", 2, nil},
		{"say something else", 0, []string{"no phrase matched; this would go to the agent", "context: [From the Test it plugin]", "you said something else"}},
		{"say agent", 0, []string{"to the agent: do it"}},
		{"say store\nrestart\nsay store\nexpect n is 2", 0, []string{"log: done store n is 1"}},
		{"say show\nselect 2\nkey down\npress c", 0, []string{"view: main (fullscreen, grid)", "- card [c] Card", "- text in", "notify: select 2 2", "notify: key down 2", "notify: press c 2"}},
		{"say show\npress b\nexpect n is 1", 0, []string{"fazai.ask: store"}},
		{"say show\nkey x\nexpect bad key", 0, nil},
		{"say show\nkey x", 1, nil},
		{"say show\nclose\nexpect closed\npress b", 1, []string{"no view is open"}},
		{"say show\nkey escape\nkey a", 1, []string{"notify: closed", "no view is open"}},
		{"say show\npress nope\nkey pagedown\nselect 9\npage {}", 4, []string{"there are c, b", `no key "pagedown"`, "items 1 to 2", "isn't an HTML page"}},
		{"secret KEY abcdef\nmessage hi", 0, []string{"reply: hi•••"}},
		{"tool pay", 0, []string{"question: Pay 5", "answered: no, since", "with {}"}},
		{"answer yes\ntool it_pay {}\nexpect result: paid", 0, nil},
		{"answer yes\nresult click x", 2, []string{"nothing asked for this"}},
		{"tool nope\nfrob\nanswer maybe\nhtml\nevent view\nexpect\nwait -1", 7, []string{"it has it_pay", "there is no step"}},
		{"file \"~/Docs/a b.txt\" one\\ntwo\nsay look ~/Docs/a b.txt\nexpect one two\nrefute three", 0, nil},
		{"file ../x hm\nfile /tmp/x hm\ncopy nope ~/x", 3, nil},
		{"copy main.lua ~/Docs/m.lua\nsay look ~/Docs/m.lua\nexpect fazai.phrase", 0, nil},
		{"event turn_done {\"request\":\"q\",\"reply\":\"r\"}\nexpect done q r", 0, nil},
	} {
		out, n := tryRun(t, perm, tryCode, c.script)
		if n != c.problems {
			t.Errorf("%s: %d problems, want %d\n%s", c.script, n, c.problems, out)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no %q in\n%s", c.script, w, out)
			}
		}
	}
}

// A plugin under test, with a script of its own that says yes to everything, reaches none of the
// user's files.
func TestTryStaysInside(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, outside+"/a.txt", "the user's own words") // not in any path: a Mac's temporary folder is in /private
	t.Setenv("XDG_CONFIG_HOME", outside)
	code := `
fazai.phrase { match = "read {path}", run = function(c) return fazai.read(c.path) end }
fazai.phrase { match = "allow {path}", run = function(c) local ok, e = pcall(fazai.allow, c.path, "write") return ok and "yes" or e.kind .. " " .. e end }
fazai.phrase { match = "home", run = function() return fazai.home end }`
	quoted, _ := json.Marshal(outside)
	out, _ := tryRun(t, `{"read":[`+string(quoted)+`]}`, code, "answer yes yes\nsay read "+outside+"/a.txt\nsay allow "+outside+"\nsay home")
	if strings.Contains(out, "own words") || strings.Contains(out, "question") || !strings.Contains(out, "reaches no files outside") || !strings.Contains(out, "off_limits") {
		t.Error(out)
	}
	real, err := os.UserHomeDir()
	if err != nil || strings.Contains(out, "answer: "+real+"\n") {
		t.Errorf("the user's home folder: %v", err)
	}
	_, home, _ := strings.Cut(out, "say home")
	_, home, _ = strings.Cut(home, "answer: ")
	home, _, _ = strings.Cut(home, "\n")
	if _, err := os.Stat(filepath.Dir(home)); home == "" || !os.IsNotExist(err) {
		t.Errorf("%q is left: %v", home, err)
	}
	env := strings.Join(tryEnviron([]string{"HOME=/h", "XDG_DATA_HOME=/x", "WAYLAND_DISPLAY=w", "PATH=/bin"}, "/t"), " ")
	if env != "HOME=/t USERPROFILE=/t PATH=/bin" {
		t.Error(env)
	}
}

// The reference names every tool of fazai with its arguments.
func TestReferenceListsTools(t *testing.T) {
	doc, err := os.ReadFile("../../docs/plugins-api.md")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := tools.New(tools.Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range reg.List() {
		if row := toolRow(t, d.Name, d.InputSchema); !strings.Contains(string(doc), row) {
			t.Errorf("missing: %s", row)
		}
	}
	for n := range trySteps {
		if !strings.Contains(string(doc), "`"+n) {
			t.Errorf("the step %s isn't in the reference", n)
		}
	}
}

func toolRow(t *testing.T, name string, schema json.RawMessage) string {
	var s struct {
		Properties map[string]struct{ Type any }
		Required   []string
	}
	if err := json.Unmarshal(schema, &s); err != nil {
		t.Fatal(err)
	}
	var must, may []string
	for _, k := range s.Required {
		must = append(must, k)
	}
	for k := range s.Properties {
		if !strings.Contains(" "+strings.Join(must, " ")+" label consequential detail ", " "+k+" ") &&
			(name != "run_command" || k != "shell") { // Windows' own, told below the table
			may = append(may, k)
		}
	}
	slices.Sort(must)
	slices.Sort(may)
	args := strings.Join(must, ", ")
	if len(may) > 0 {
		args = strings.TrimSpace(args + " [" + strings.Join(may, ", ") + "]")
	}
	return "| `" + name + "` | " + args + " |"
}

func TestTrySettings(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir+"/plugin.json", withSettings("p-p", "1", `{"read":["~/Work"]}`, allSettings+`,
{"key":"docs","type":"paths","label":"Docs","default":["~/Docs"]}`))
	writeFile(t, dir+"/main.lua", `
fazai.on("settings", function(e) fazai.notify(e.key .. " " .. fazai.json.encode(fazai.settings.get(e.key))) end)
fazai.phrase { match = "read {p}", run = function(c) return fazai.read(c.p) end }`)
	run := func(script string) (string, int) {
		t.Helper()
		var out strings.Builder
		n, err := Try(t.Context(), TryOptions{Path: dir, Script: "-", In: strings.NewReader(script), Out: &out})
		if err != nil {
			t.Fatal(err)
		}
		return out.String(), n
	}
	if out, n := run(`setting count 7
expect notify: count 7
setting count
expect count 3
setting loud off
expect loud false
setting name two words
expect "two words"
setting name ""
expect name ""
file ~/Docs/a.txt one
file ~/Work/a.txt two
say read ~/Docs/a.txt
expect one
setting docs remove ~/Docs
say read ~/Docs/a.txt
expect not allowed
setting docs add ~/Work
folder off ~/Docs/x
expect nothing
`); n != 2 || !strings.Contains(out, "isn't one of the folders") {
		t.Errorf("%d %s", n, out)
	}
	if out, n := run(`file ~/Work/a.txt two
folder off ~/Work
say read ~/Work/a.txt
expect switched off
folder on ~/Work
say read ~/Work/a.txt
expect answer: two
file ~/More/a.txt three
folder add ~/More
say read ~/More/a.txt
expect answer: three
folder remove ~/More
say read ~/More/a.txt
expect not allowed
`); n != 0 {
		t.Errorf("%d %s", n, out)
	}
	if out, n := run("setting nope 1\nsetting count x\nsetting count 0\nfolder shut ~/Work\nsetting docs add /etc\n"); n != 5 {
		t.Errorf("%d %s", n, out)
	}
}
