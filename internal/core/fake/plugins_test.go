package fake

import (
	"reflect"
	"slices"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

func TestPlugins(t *testing.T) {
	p := NewPlugins()
	list := p.List()
	if len(list) == 0 {
		t.Fatal("no plugins")
	}
	on := !list[0].Enabled
	list[0].Name = "changed"
	if err := p.SetEnabled(list[0].ID, on); err != nil {
		t.Fatal(err)
	}
	if got := p.List()[0]; got.Enabled != on || got.Name == "changed" {
		t.Errorf("after the switch: %+v", got)
	}
	for _, i := range list {
		if err := p.Remove(i.ID); (err != nil) != i.BuiltIn {
			t.Errorf("removing %s: %v", i.ID, err)
		}
	}
	if p.SetEnabled("none", true) == nil || p.Remove("none") == nil {
		t.Error("an unknown plugin was changed")
	}
}

func TestPluginSettings(t *testing.T) {
	p := NewPlugins()
	value := func(key string) any {
		for _, s := range p.List()[2].Settings {
			if s.Key == key {
				return s.Value
			}
		}
		t.Fatalf("no setting %s", key)
		return nil
	}
	kinds := map[core.PluginSettingType]bool{}
	for _, s := range p.List()[2].Settings {
		kinds[s.Type] = true
	}
	if len(kinds) != 6 {
		t.Errorf("the demo shows %v, want every type", kinds)
	}
	before := p.List()
	for _, c := range []struct {
		key     string
		v, want any
		ok      bool
	}{
		{"sound", false, false, true}, {"seconds", 12.0, 12.0, true}, {"seconds", 99.0, 12.0, false},
		{"seconds", "x", 12.0, false}, {"shape", "tall", "tall", true}, {"shape", "round", "tall", false},
		{"quality", nil, 70.0, true}, {"sign", "Ana", "Ana", true},
		{"drafts", []string{"/a"}, []string{"/a"}, true}, {"drafts", []string{"/a", "~/.ssh/id"}, []string{"/a"}, false},
		{"photos", nil, []string{}, true},
	} {
		if err := p.SetSetting("clips", c.key, c.v); (err == nil) != c.ok || !reflect.DeepEqual(value(c.key), c.want) {
			t.Errorf("%s to %v: %v, now %v", c.key, c.v, err, value(c.key))
		}
	}
	if !reflect.DeepEqual(before, NewPlugins().List()) {
		t.Error("a list read earlier changed")
	}
}

func TestPluginFolders(t *testing.T) {
	p := NewPlugins()
	has := func(path string) bool {
		return slices.ContainsFunc(p.List()[0].Folders, func(f core.PluginFolder) bool { return f.Path == path && f.On })
	}
	if err := p.SetFolder("gallery", "~/Designs", false, false); err != nil || has("~/Designs") || len(p.List()[0].Folders) != 3 {
		t.Errorf("switching off: %v, %+v", err, p.List()[0].Folders)
	}
	if err := p.SetFolder("gallery", "/srv/art", true, false); err != nil || !has("/srv/art") {
		t.Errorf("adding: %v", err)
	}
	if err := p.SetFolder("gallery", "/srv/art", false, false); err != nil || len(p.List()[0].Folders) != 3 {
		t.Errorf("removing: %v", err)
	}
	for _, path := range []string{"~/.ssh", "art"} {
		if p.SetFolder("gallery", path, true, false) == nil {
			t.Errorf("%s was added", path)
		}
	}
}
