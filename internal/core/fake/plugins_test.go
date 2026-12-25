package fake

import "testing"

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
