package sway

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/desktop"
)

// A tree as sway 1.11 sends it, cut to what matters: two monitors, one left of the origin, tabs, a
// floating group, an X11 window, a hidden workspace and the scratchpad.
const tree = `{"id":1,"type":"root","name":"root","focused":false,"focus":[20,10,2],"nodes":[
 {"id":2,"type":"output","name":"__i3","focus":[3],"nodes":[
  {"id":3,"type":"workspace","name":"__i3_scratch","focus":[4],"nodes":[],"floating_nodes":[
   {"id":4,"type":"floating_con","name":"Notes","pid":104,"app_id":"notes","visible":false,"focus":[],"rect":{"x":5,"y":5,"width":50,"height":50},"window_rect":{"x":0,"y":0,"width":50,"height":50}}]}]},
 {"id":10,"type":"output","name":"DP-1","focus":[12,11],"nodes":[
  {"id":11,"type":"workspace","name":"1","focus":[13],"floating_nodes":[],"nodes":[
   {"id":13,"type":"con","name":"Hidden","pid":113,"app_id":"a","visible":false,"rect":{"x":-1024,"y":0,"width":1024,"height":768},"window_rect":{"x":2,"y":0,"width":1020,"height":766}}]},
  {"id":12,"type":"workspace","name":"2: web","focus":[15,14],"floating_nodes":[],"nodes":[
   {"id":14,"type":"con","name":null,"pid":114,"app_id":null,"window_properties":{"class":"XTerm"},"visible":true,"rect":{"x":-1024,"y":24,"width":512,"height":744},"window_rect":{"x":2,"y":0,"width":508,"height":742}},
   {"id":15,"type":"con","name":"a tab","pid":115,"app_id":"b","visible":true,"rect":{"x":-512,"y":0,"width":512,"height":768},"window_rect":{"x":0,"y":0,"width":512,"height":768}}]}]},
 {"id":20,"type":"output","name":"eDP-1","focus":[21],"nodes":[
  {"id":21,"type":"workspace","name":"3","focus":[22,25],"nodes":[
   {"id":25,"type":"con","name":"Tiled","pid":125,"app_id":"c","visible":true,"rect":{"x":0,"y":0,"width":800,"height":500},"window_rect":{"x":0,"y":0,"width":800,"height":500}}],
   "floating_nodes":[{"id":22,"type":"floating_con","name":null,"focus":[24,23],"nodes":[
    {"id":23,"type":"con","name":"left","pid":123,"app_id":"d","visible":true,"rect":{"x":100,"y":124,"width":200,"height":100},"window_rect":{"x":2,"y":0,"width":196,"height":98}},
    {"id":24,"type":"con","name":"right","pid":124,"app_id":"d","visible":true,"focused":FOCUS,"rect":{"x":300,"y":124,"width":200,"height":100},"window_rect":{"x":2,"y":0,"width":196,"height":98}}]}]}]}]}`

func parse(t *testing.T, s string) *node {
	t.Helper()
	var n node
	if err := json.Unmarshal([]byte(s), &n); err != nil {
		t.Fatal(err)
	}
	return &n
}

func TestWindows(t *testing.T) {
	want := []desktop.Window{
		{ID: "sway:4", AppID: "notes", Title: "Notes", PID: 104, Workspace: "scratchpad", Floating: true},
		{ID: "sway:13", AppID: "a", Title: "Hidden", PID: 113, Workspace: "1", Output: "DP-1"},
		{ID: "sway:14", AppID: "XTerm", PID: 114, Workspace: "2: web", Output: "DP-1", Bounds: desktop.Rect{X: -1022, Y: 24, W: 508, H: 742}},
		{ID: "sway:15", AppID: "b", Title: "a tab", PID: 115, Workspace: "2: web", Output: "DP-1", Bounds: desktop.Rect{X: -512, W: 512, H: 768}},
		{ID: "sway:25", AppID: "c", Title: "Tiled", PID: 125, Workspace: "3", Output: "eDP-1", Bounds: desktop.Rect{W: 800, H: 500}},
		{ID: "sway:23", AppID: "d", Title: "left", PID: 123, Workspace: "3", Output: "eDP-1", Floating: true, Bounds: desktop.Rect{X: 102, Y: 124, W: 196, H: 98}},
		{ID: "sway:24", AppID: "d", Title: "right", PID: 124, Workspace: "3", Output: "eDP-1", Floating: true, Focused: true, Bounds: desktop.Rect{X: 302, Y: 124, W: 196, H: 98}},
	}
	// Focused, and with the keyboard at a layer surface, when only the focus order tells.
	for _, focus := range []string{"true", "false"} {
		got := windows(parse(t, strings.Replace(tree, "FOCUS", focus, 1)))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("focused %s:\n got %+v\nwant %+v", focus, got, want)
		}
	}
}

func TestNoWindowHasFocus(t *testing.T) {
	for name, s := range map[string]string{
		"empty workspace":   `{"type":"root","focus":[2],"nodes":[{"id":2,"type":"output","focus":[3],"nodes":[{"id":3,"type":"workspace","focused":true}]}]}`,
		"nothing marked":    `{"type":"root","focus":[2],"nodes":[{"id":2,"type":"output","focus":[3],"nodes":[{"id":3,"type":"workspace"}]}]}`,
		"a group of two":    `{"type":"root","focus":[2],"nodes":[{"id":2,"type":"con","focused":true,"focus":[3],"nodes":[{"id":3,"type":"con","pid":1}]}]}`,
		"no monitor at all": `{"type":"root"}`,
	} {
		if f := focusedWindow(parse(t, s)); f != nil {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

// serve answers like sway: one reply per kind of request. It returns the commands it was given.
func serve(t *testing.T, reply func(kind uint32, payload string) (string, []byte)) *Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			head := make([]byte, 14)
			if _, err := io.ReadFull(conn, head); err == nil {
				payload := make([]byte, binary.NativeEndian.Uint32(head[6:]))
				io.ReadFull(conn, payload)
				kind := binary.NativeEndian.Uint32(head[10:])
				m, body := reply(kind, string(payload))
				out := binary.NativeEndian.AppendUint32([]byte(m), uint32(len(body)))
				conn.Write(append(binary.NativeEndian.AppendUint32(out, kind), body...))
			}
			conn.Close()
		}
	}()
	return &Client{Socket: path}
}

func TestFocus(t *testing.T) {
	ctx := context.Background()
	var command string
	answer, focused := `[{"success":true}]`, "true"
	c := serve(t, func(kind uint32, payload string) (string, []byte) {
		if kind == runCommand {
			command = payload
			return magic, []byte(answer)
		}
		return magic, []byte(strings.Replace(tree, "FOCUS", focused, 1))
	})
	if err := c.Focus(ctx, "sway:24"); err != nil || command != "[con_id=24] focus" {
		t.Errorf("%q, %v", command, err)
	}
	if o, err := c.FocusedOutput(ctx); o != "eDP-1" || err != nil {
		t.Errorf("focused output %q, %v", o, err)
	}
	if err := c.Focus(ctx, "sway:25"); err == nil || !strings.Contains(err.Error(), "did not take focus") {
		t.Errorf("a window that stays in the back: %v", err)
	}
	answer = `[{"success":false,"error":"No matching node."}]`
	if err := c.Focus(ctx, "sway:24"); err == nil || !strings.Contains(err.Error(), "No matching node") {
		t.Errorf("a closed window: %v", err)
	}
	command = ""
	for _, id := range []string{"niri:24", "24", "sway:", "sway:1] kill; [con_id=2"} {
		if err := c.Focus(ctx, id); err == nil || command != "" {
			t.Errorf("%q: %v, sent %q", id, err, command)
		}
	}
}

func TestBadReplies(t *testing.T) {
	ctx := context.Background()
	for name, r := range map[string][2]string{"magic": {"i3-ipd", tree}, "JSON": {magic, "{"}, "not a tree": {magic, "{}"}} {
		c := serve(t, func(uint32, string) (string, []byte) { return r[0], []byte(r[1]) })
		if _, err := c.List(ctx); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	t.Setenv("SWAYSOCK", "")
	if _, _, err := (&Client{}).Focused(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a socket: %v", err)
	}
	if _, err := (&Client{Socket: "/nonexistent/s"}).List(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a dead socket: %v", err)
	}
}
