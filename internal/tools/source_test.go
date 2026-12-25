package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
)

type fakeSource struct {
	tools  []string
	hidden map[string]bool
	prep   map[string]Prepared
	err    error
	asked  []string
}

func (f *fakeSource) List() []mcp.Tool {
	var out []mcp.Tool
	for _, n := range f.tools {
		out = append(out, mcp.Tool{Name: n, InputSchema: json.RawMessage(`{"type":"object"}`)})
	}
	return out
}
func (f *fakeSource) Hidden(name string) bool { return f.hidden[name] }
func (f *fakeSource) Prepare(_ context.Context, name string, _ json.RawMessage) (Prepared, bool, error) {
	f.asked = append(f.asked, name)
	p, ok := f.prep[name]
	return p, ok, f.err
}

func names(list []mcp.Tool) string {
	var out []string
	for _, t := range list {
		out = append(out, t.Name)
	}
	return strings.Join(out, ",")
}

func TestSourceListAndHidden(t *testing.T) {
	plain, err := New(Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{tools: []string{"video_make", "click", "wait", "video_make", "ttb_panes"}, hidden: map[string]bool{"wait": true}}
	r, err := New(Dependencies{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(names(plain.List()), ",wait,", ",", 1) + ",video_make,ttb_panes"
	if got := names(r.List()); got != want {
		t.Fatalf("list\n got %s\nwant %s", got, want)
	}
	// A hidden tool is unknown, and a Source can't answer for it or for any other built-in.
	src.prep = map[string]Prepared{"wait": {Run: func(context.Context) (mcp.CallResult, error) { return mcp.CallResult{}, nil }}}
	for _, name := range []string{"wait", "nope"} {
		if _, err := r.Prepare(context.Background(), name, json.RawMessage(`{}`)); err == nil || err.Error() != `tools: unknown tool "`+name+`"` {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := r.Prepare(context.Background(), "windows", json.RawMessage(`{"x":1}`)); err == nil {
		t.Fatal("built-in validation skipped")
	}
	if got := strings.Join(src.asked, ","); got != "nope" {
		t.Fatalf("the Source was asked for %s", got)
	}
}

func TestBrowserHidden(t *testing.T) {
	src := &fakeSource{tools: []string{"browser_extra"}, hidden: map[string]bool{}}
	r, err := New(Dependencies{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range wantBrowserToolNames {
		if r.BrowserHidden() {
			t.Fatalf("hidden with %d tools left", len(wantBrowserToolNames)-i)
		}
		src.hidden[n] = true
	}
	if !r.BrowserHidden() {
		t.Fatal("not hidden although every built-in browser tool is")
	}
	if plain, _ := New(Dependencies{}); plain.BrowserHidden() {
		t.Fatal("hidden without a Source")
	}
}

func TestSourcePrepare(t *testing.T) {
	ran := 0
	run := func(context.Context) (mcp.CallResult, error) { ran++; return textResult("ok"), nil }
	src := &fakeSource{prep: map[string]Prepared{
		"p_read": {Step: core.Step{Tool: "run_command", Title: "Reading"}, Run: run},
		"p_act":  {Mutates: true, Consequential: true, MandatoryApproval: true, Run: run},
		"p_none": {},
	}}
	r, err := New(Dependencies{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := r.Prepare(ctx, "p_read", nil)
	if err != nil || p.Mutates || p.RequiresTakeover || p.Consequential || p.MandatoryApproval || !p.FromSource ||
		p.Step.Tool != "p_read" || p.Step.Title != "Reading" {
		t.Fatalf("p_read %+v, %v", p, err)
	}
	if _, err := p.Run(ctx); err != nil || r.effects != 0 {
		t.Fatalf("a read counted as an effect: %v, %d", err, r.effects)
	}
	p, err = r.Prepare(ctx, "p_act", nil)
	if err != nil || !p.Mutates || !p.RequiresTakeover || !p.Consequential || !p.MandatoryApproval || !p.FromSource {
		t.Fatalf("p_act %+v, %v", p, err)
	}
	if r.effects != 0 {
		t.Fatal("preparing counted as an effect")
	}
	if _, err := p.Run(ctx); err != nil || r.effects != 1 || ran != 2 {
		t.Fatalf("effects %d, ran %d, %v", r.effects, ran, err)
	}
	if _, err := r.Prepare(ctx, "p_none", nil); err == nil {
		t.Fatal("prepared a tool that can't run")
	}
	src.err = errors.New("bad prompt")
	if _, err := r.Prepare(ctx, "p_read", nil); err == nil || err.Error() != "bad prompt" {
		t.Fatalf("source error %v", err)
	}
	if p, err := r.Prepare(ctx, "windows", nil); err != nil || p.FromSource {
		t.Fatalf("built-in %+v, %v", p, err)
	}
}
