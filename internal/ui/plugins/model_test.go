package plugins

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
)

func info(id string, on bool, may ...string) core.PluginInfo {
	return core.PluginInfo{ID: id, Name: strings.ToUpper(id), Enabled: on, Permissions: may}
}

func TestTurningOnAsksFirst(t *testing.T) {
	m := &model{}
	m.setInfos([]core.PluginInfo{info("a", false, "Use the network"), info("b", false), info("c", true, "Use the network")})
	if m.flip("a", true) {
		t.Fatal("a plugin that wants something went on without a question")
	}
	v := m.find("a").view()
	if v.ask != askTurnOn || v.granting != "Use the network" || v.on {
		t.Errorf("the question is %+v", v)
	}
	if !m.flip("b", true) {
		t.Error("a plugin that wants nothing asks")
	}
	if !m.flip("c", false) {
		t.Error("turning off asks")
	}
	if m.flip("c", false) {
		t.Error("a second press while busy acts again")
	}
	if q, _ := m.confirm("b"); q != askNothing {
		t.Error("a plugin with no question can be confirmed")
	}
	q, shown := m.confirm("a")
	if q != askTurnOn || !slices.Equal(shown, []string{"Use the network"}) {
		t.Errorf("confirmed %v %v", q, shown)
	}
}

func TestOneQuestionAtATime(t *testing.T) {
	m := &model{}
	m.setInfos([]core.PluginInfo{info("a", false, "x"), info("b", true)})
	m.flip("a", true)
	m.remove("b")
	if m.find("a").ask != askNothing || m.find("b").ask != askRemove {
		t.Error("both cards ask")
	}
	m.cancel("b")
	if m.find("b").ask != askNothing {
		t.Error("cancel left the question")
	}
	m.setInfos([]core.PluginInfo{{ID: "g", BuiltIn: true}})
	m.remove("g")
	if m.find("g").ask != askNothing || m.find("g").view().removable {
		t.Error("a plugin that comes with fazai can be removed")
	}
}

// moody is a core.Plugins whose permissions change behind the page's back.
type moody struct {
	core.Plugins
	list    []core.PluginInfo
	enabled bool
	err     error
}

func (p *moody) List() []core.PluginInfo            { return p.list }
func (p *moody) SetEnabled(_ string, on bool) error { p.enabled = on; return p.err }

func TestPermissionsThatChangedAreAskedAgain(t *testing.T) {
	m := &model{}
	m.setInfos([]core.PluginInfo{info("a", false, "Read files")})
	m.flip("a", true)
	q, shown := m.confirm("a")
	p := &moody{list: []core.PluginInfo{info("a", false, "Read files", "Run commands")}}
	r := change(p, "a", q, true, shown)
	if p.enabled || !r.stale {
		t.Fatal("it was turned on with permissions nobody saw")
	}
	m.done("a", r)
	v := m.find("a").view()
	if v.ask != askTurnOn || !v.changed || !strings.Contains(v.granting, "Run commands") {
		t.Errorf("the new question is %+v", v)
	}
	q, shown = m.confirm("a")
	if r = change(p, "a", q, true, shown); !p.enabled || r.stale {
		t.Error("the second answer didn't turn it on")
	}
}

func TestFailuresStayOnTheCard(t *testing.T) {
	m := &model{}
	list := []core.PluginInfo{info("a", true)}
	m.setInfos(list)
	m.flip("a", false)
	m.done("a", change(&moody{list: list, err: errors.New("disk full")}, "a", askNothing, false, nil))
	if v := m.find("a").view(); v.problem != "disk full" || v.busy || !v.on {
		t.Errorf("after a failure: %+v", v)
	}
	m.setInfos(list)
	if m.find("a").failure == "" {
		t.Error("reading the same list again hid the failure")
	}
}

func TestPluginTextCantLie(t *testing.T) {
	v := (&entry{info: core.PluginInfo{ID: "a", Name: "Nice\u202eelif", Permissions: []string{"Read files\nNothing else"}}}).view()
	if strings.ContainsRune(v.name, '\u202e') || strings.Contains(v.may, "\n") {
		t.Errorf("name %q, may %q", v.name, v.may)
	}
}

func TestDetailsOpenOneByOne(t *testing.T) {
	m := &model{}
	list := []core.PluginInfo{info("a", true, "x"), info("b", false, "x")}
	m.setInfos(list)
	if m.find("a").view().open {
		t.Error("a row starts open")
	}
	m.toggle("a")
	m.setInfos(list)
	if !m.find("a").view().open || m.find("b").view().open {
		t.Error("reading the list again changed what is open")
	}
	// A question shows what is granted, whether or not the row is open.
	m.flip("b", true)
	if v := m.find("b").view(); v.open || v.granting != "x" {
		t.Errorf("the question is %+v", v)
	}
	m.toggle("a")
	if m.find("a").view().open {
		t.Error("a second press leaves it open")
	}
}

func TestAgainstTheFake(t *testing.T) {
	p := fake.NewPlugins()
	n := len(p.List())
	if r := change(p, "clips", askRemove, false, nil); r.failure != "" || len(r.infos) != n-1 {
		t.Errorf("removing: %+v", r)
	}
	if r := change(p, "gallery", askRemove, false, nil); r.failure == "" || len(r.infos) != n-1 {
		t.Errorf("removing one of fazai's own: %+v", r)
	}
}
