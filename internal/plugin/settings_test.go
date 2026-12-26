package plugin

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

// withSettings is a manifest with permissions and the text of a settings list.
func withSettings(id, version, permissions, settings string) string {
	return `{"id":"` + id + `","name":"Test ` + id + `","version":"` + version + `","api":1,"permissions":` + permissions + `,"settings":[` + settings + `]}`
}

const allSettings = `
{"key":"loud","type":"toggle","label":"Loud","default":true},
{"key":"count","type":"number","label":"Count","hint":"How many","min":1,"default":3,"unit":"s"},
{"key":"speed","type":"slider","label":"Speed","min":0.5,"max":2,"step":0.1,"default":1},
{"key":"name","type":"text","label":"Name","default":"Ana"},
{"key":"mode","type":"choice","label":"Mode","default":"b","choices":[{"value":"a","label":"First"},{"value":"b"}]},
{"key":"places","type":"paths","label":"Places","access":"none","default":["~/x"]}`

const reader = `
local seen = {}
fazai.on("settings", function(e) seen[#seen + 1] = e.key .. "=" .. fazai.json.encode(fazai.settings.get(e.key)) end)
fazai.tool { name = "get", description = "d", params = { k = { type = "string" } }, run = function(a) return math.type(fazai.settings.get(a.k)) or type(fazai.settings.get(a.k)) end }
fazai.tool { name = "json", description = "d", params = { k = { type = "string" } }, run = function(a) return fazai.json.encode(fazai.settings.get(a.k)) end }
fazai.tool { name = "seen", description = "d", run = function() return table.concat(seen, " ") end }
fazai.phrase { match = function() return "hello " .. fazai.settings.get("name") end, run = function() return "hi" end }`

func (r *rig) put(manifest, code string) Installed {
	r.t.Helper()
	res, err := r.Install(makeZip(r.t, map[string]string{"plugin.json": manifest, "main.lua": code}), false)
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

func (r *rig) on(id string) {
	r.t.Helper()
	if err := r.Enable(id, r.get(id).Hash); err != nil {
		r.t.Fatal(err)
	}
	if i := r.get(id); i.Error != "" {
		r.t.Fatalf("%s: %s", id, i.Error)
	}
}

func (i Info) value(key string) any {
	for _, s := range i.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return "no such setting"
}

func TestSettingsManifest(t *testing.T) {
	parse := func(settings string) error {
		_, err := parseManifest([]byte(withSettings("p-p", "1", `{"read":["~/Docs"]}`, settings)), false)
		return err
	}
	if err := parse(allSettings); err != nil {
		t.Fatal(err)
	}
	many := func(n int, one string) string {
		list := make([]string, n)
		for i := range list {
			list[i] = strings.ReplaceAll(one, "#", string(rune('a'+i/26))+string(rune('a'+i%26)))
		}
		return strings.Join(list, ",")
	}
	for settings, want := range map[string]string{
		`{"key":"Bad","type":"toggle","label":"x"}`:                                                                       `"Bad": the key`,
		`{"key":"a","type":"dial","label":"x"}`:                                                                           `"a": the type`,
		`{"key":"a","type":"toggle"}`:                                                                                     `"label" is missing`,
		`{"key":"a","type":"toggle","label":"x\u202e"}`:                                                                   `can't be shown`,
		`{"key":"a","type":"toggle","label":"x","hint":"a\nb"}`:                                                           `"hint"`,
		`{"key":"a","type":"toggle","label":"x","colour":1}`:                                                              `"a": unknown field`,
		`{"key":"a","type":"toggle","label":"x","min":1}`:                                                                 `a toggle has no "min"`,
		`{"key":"a","type":"text","label":"x","choices":[]}`:                                                              `a text has no "choices"`,
		`{"key":"a","type":"number","label":"x","default":1,"access":"read"}`:                                             `a number has no "access"`,
		`{"key":"a","type":"toggle","label":"x","default":"yes"}`:                                                         `"a": default: it must be true or false`,
		`{"key":"a","type":"toggle","label":"x","default":null}`:                                                          `is null`,
		`{"key":"a","type":"number","label":"x"}`:                                                                         `default is missing`,
		`{"key":"a","type":"number","label":"x","default":1e999}`:                                                         `"a"`,
		`{"key":"a","type":"number","label":"x","default":0,"min":1}`:                                                     `1 or more`,
		`{"key":"a","type":"number","label":"x","default":1,"step":0}`:                                                    `above 0`,
		`{"key":"a","type":"number","label":"x","default":1.5}`:                                                           `in steps of 1`,
		`{"key":"a","type":"number","label":"x","default":1,"min":"1"}`:                                                   `"a"`,
		`{"key":"a","type":"slider","label":"x","default":1,"min":0}`:                                                     `needs min and max`,
		`{"key":"a","type":"slider","label":"x","default":1,"min":1,"max":1}`:                                             `below max`,
		`{"key":"a","type":"slider","label":"x","default":1,"min":0,"max":1,"step":2}`:                                    `step is larger`,
		`{"key":"a","type":"text","label":"x","default":"a\u200bb"}`:                                                      `can't be shown`,
		`{"key":"a","type":"choice","label":"x","default":"a","choices":[{"value":"a"}]}`:                                 `2 to 20`,
		`{"key":"a","type":"choice","label":"x","default":"c","choices":[{"value":"a"},{"value":"b"}]}`:                   `one of a, b`,
		`{"key":"a","type":"choice","label":"x","default":"a","choices":[{"value":"a"},{"value":"a"}]}`:                   `twice`,
		`{"key":"a","type":"choice","label":"x","default":"a","choices":[{"value":"a","tip":"?"},{"value":"b"}]}`:         `unknown field`,
		`{"key":"a","type":"choice","label":"x","default":"aa","choices":[` + many(21, `{"value":"#"}`) + `]}`:            `2 to 20`,
		`{"key":"a","type":"paths","label":"x","access":"all"}`:                                                           `access must be`,
		`{"key":"a","type":"paths","label":"x","access":""}`:                                                              `access must be`,
		`{"key":"a","type":"paths","label":"x","default":"~/x"}`:                                                          `list of paths`,
		`{"key":"a","type":"paths","label":"x","default":["~/x",1]}`:                                                      `list of paths`,
		`{"key":"a","type":"paths","label":"x","default":["~/"]}`:                                                         `too broad`,
		`{"key":"a","type":"paths","label":"x","default":["~/a/../.."]}`:                                                  `. or ..`,
		`{"key":"a","type":"paths","label":"x","default":["x"]}`:                                                          `start with ~/`,
		`{"key":"a","type":"paths","label":"x","default":["~/x","~/x"]}`:                                                  `twice`,
		`{"key":"a","type":"paths","label":"x","default":["~/Docs"]}`:                                                     `in permissions too`,
		`{"key":"a","type":"paths","label":"x","access":"none","default":[` + many(51, `"~/#"`) + `]}`:                    `more than 50`,
		many(2, `{"key":"##","type":"paths","label":"x","default":[`+strings.ReplaceAll(many(40, `"~/#"`), "#", "")+`]}`): ``,
		`{"key":"a","type":"toggle","label":"x"},{"key":"a","type":"text","label":"x"}`:                                   `declared twice`,
		many(25, `{"key":"#","type":"toggle","label":"x"}`):                                                               `at most 24`,
		`5`: `must be a list of`,
	} {
		if err := parse(settings); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", clip(settings, 120), err, want)
		}
	}
	// Default paths count among the permissions, which stay readable.
	if err := parse(`{"key":"a","type":"paths","label":"x","default":[` + many(40, `"~/a#"`) + `]},{"key":"b","type":"paths","label":"x","default":[` + many(40, `"~/b#"`) + `]}`); err == nil || !strings.Contains(err.Error(), "at most 64") {
		t.Errorf("%v", err)
	}
}

func TestSettings(t *testing.T) {
	r := newRig(t).start()
	r.put(withSettings("p-p", "1", "{}", allSettings), reader)
	r.on("p-p")
	get := func(tool, key, want string) {
		t.Helper()
		if got, err := r.call(t.Context(), "p_p_"+tool, `{"k":"`+key+`"}`); got != want {
			t.Errorf("%s %s: %q %v, want %q", tool, key, got, err, want)
		}
	}
	get("get", "count", "integer")
	get("get", "speed", "integer")
	get("get", "loud", "boolean")
	get("json", "mode", `"b"`)
	get("json", "places", `[`+inJSON(filepath.Join(r.home, "x"))+`]`)
	if _, err := r.call(t.Context(), "p_p_get", `{"k":"nope"}`); err == nil || !strings.Contains(err.Error(), `no setting "nope"`) {
		t.Errorf("%v", err)
	}
	i := r.get("p-p")
	if len(i.Settings) != 6 || i.Settings[1].Unit != "s" || i.Settings[1].Max != nil || i.Settings[1].Step != 1 || *i.Settings[2].Max != 2 ||
		i.Settings[4].Choices[1].Label != "b" || i.Settings[4].Choices[0].Label != "First" || i.Settings[5].Access != core.PathNone || i.TakesFolders {
		t.Errorf("%+v", i.Settings)
	}
	in := r.current("p-p").in
	for _, c := range []struct {
		key   string
		value any
		want  any
		err   string
	}{
		{"loud", false, false, ""},
		{"loud", "false", nil, "“Loud”: it must be true or false"},
		{"loud", 0.0, nil, "true or false"},
		{"count", 7.0, 7.0, ""},
		{"count", 0.0, nil, "1 or more"},
		{"count", math.NaN(), nil, "too large"},
		{"count", math.Inf(1), nil, "too large"},
		{"count", 1.5, nil, "steps of 1"},
		{"count", "7", nil, "a number"},
		{"speed", 0.1 + 0.2 + 0.9, 1.2, ""}, // 1.2000000000000002
		{"speed", 2.0, 2.0, ""},
		{"speed", 2.1, nil, "0.5 to 2"},
		{"name", "Bia", "Bia", ""},
		{"name", "a\nb", nil, "one line"},
		{"name", "a\u202eb", nil, "one line"},
		{"name", strings.Repeat("a", 501), nil, "longer than 500"},
		{"mode", "a", "a", ""},
		{"mode", "First", nil, "one of a, b"},
		{"mode", nil, "b", ""},
		{"places", []any{"~/.ssh", systemPlace}, []string{own("~/.ssh"), filepath.FromSlash(systemPlace)}, ""}, // only words
		{"places", []string{"rel"}, nil, `"rel" must be a full path`},
		{"places", []string{"~/a\u202e"}, nil, "full path"},
		{"places", "~/x", nil, "list of paths"},
		{"nope", 1.0, nil, "no setting"},
	} {
		before := r.get("p-p").value(c.key)
		err := r.SetSetting("p-p", c.key, c.value)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) || !reflect.DeepEqual(before, r.get("p-p").value(c.key)) {
				t.Errorf("%s = %v: %v", c.key, c.value, err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(r.get("p-p").value(c.key), c.want) {
			t.Errorf("%s = %v: %v, now %v", c.key, c.value, err, r.get("p-p").value(c.key))
		}
	}
	get("json", "places", `[`+inJSON(filepath.Join(r.home, ".ssh"))+`,`+inJSON(filepath.FromSlash(systemPlace))+`]`)
	get("get", "speed", "integer")
	eventually(t, "the events", func() bool {
		s, _ := r.call(t.Context(), "p_p_seen", "{}")
		return strings.HasPrefix(s, `loud=`) && strings.Contains(s, `name="Bia"`) && strings.HasSuffix(s, inJSON(filepath.FromSlash(systemPlace))+`]`)
	})
	// The same value again is no change.
	s, _ := r.call(t.Context(), "p_p_seen", "{}")
	if err := r.SetSetting("p-p", "name", "Bia"); err != nil {
		t.Fatal(err)
	}
	if again, _ := r.call(t.Context(), "p_p_seen", "{}"); again != s {
		t.Errorf("%q", again)
	}
	if _, ok := r.Match("hello Bia"); !ok {
		t.Error("a phrase made from a setting is the old one")
	}
	if r.current("p-p").in != in {
		t.Error("a setting loaded the plugin again")
	}
	// What a caller does with the list stays its own.
	r.List()[0].Settings[5].Value.([]string)[0] = "changed"
	if v := r.get("p-p").value("places").([]string)[0]; v != own("~/.ssh") {
		t.Errorf("%q", v)
	}

	// They outlive an update, being off and a restart, and count only while they fit.
	next := strings.NewReplacer(`"min":1,"default":3`, `"min":1,"max":5,"default":2`, `"key":"loud"`, `"key":"quiet"`).Replace(allSettings)
	if res := r.put(withSettings("p-p", "2", "{}", next), reader); !res.Kept {
		t.Error("another setting turned the plugin off")
	}
	if i := r.get("p-p"); i.value("count") != 2.0 || i.value("name") != "Bia" || i.value("quiet") != true {
		t.Errorf("%+v", i.Settings)
	}
	if err := r.SetEnabled("p-p", false); err != nil {
		t.Fatal(err)
	}
	if err := r.SetSetting("p-p", "mode", "a"); err != nil { // also while it is off
		t.Fatal(err)
	}
	other, err := New(r.opt)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if i, err := other.Info("p-p"); err != nil || i.value("name") != "Bia" || i.value("mode") != "a" {
		t.Errorf("%+v %v", i.Settings, err)
	}
	if err := r.Remove("p-p"); err != nil {
		t.Fatal(err)
	}
	r.put(withSettings("p-p", "2", "{}", next), reader)
	if i := r.get("p-p"); i.value("name") != "Ana" {
		t.Errorf("%+v", i.Settings)
	}
}

// Without a handler for the event the phrases still follow.
func TestSettingWithoutHandler(t *testing.T) {
	r := newRig(t).start()
	r.put(withSettings("p-p", "1", "{}", allSettings), `fazai.phrase { match = function() return "hello " .. fazai.settings.get("name") end, run = function() end }`)
	r.on("p-p")
	if err := r.SetSetting("p-p", "name", "Bia"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new phrase", func() bool { _, ok := r.Match("hello bia"); return ok })
}

// A plugin can read its settings only: one could be a permission.
func TestSettingsAreReadOnly(t *testing.T) {
	r := newRig(t).start()
	got, err := r.eval("{}", `return tostring(fazai.settings.set) .. tostring(fazai.set_setting)`)
	if got != "nilnil" {
		t.Errorf("%q %v", got, err)
	}
}

func TestSettingsFileDamaged(t *testing.T) {
	r := newRig(t).start()
	r.put(withSettings("p-p", "1", "{}", allSettings+`,{"key":"docs","type":"paths","label":"Docs","default":["~/Docs"]}`), reader)
	r.on("p-p")
	file := r.state + "/plugins/plugins.json"
	var st map[string]any
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &st) != nil {
		t.Fatal(err)
	}
	st["settings"] = map[string]any{"p-p": map[string]any{"count": "x", "speed": 99, "mode": []int{1}, "places": "~/x", "name": nil,
		"docs": []any{map[string]any{"path": "rel", "access": "read"}}}}
	data, _ = json.Marshal(st)
	writeFile(t, file, string(data))
	other, err := New(r.opt)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	i, err := other.Info("p-p")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range i.Settings {
		if !reflect.DeepEqual(s.Value, s.Default) {
			t.Errorf("%s: %v", s.Key, s.Value)
		}
	}
}
