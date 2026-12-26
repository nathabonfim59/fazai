//go:build !windows

package hyprland

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nathabonfim59/fazai/internal/desktop"
)

// What Hyprland 0.57.2 sends, cut to what matters: a monitor left of the origin with a special
// workspace open, one at scale 2 and one on its side.
const monitors57 = `[
 {"id":1,"name":"DP-1","width":1024,"height":768,"x":-1024,"y":0,"scale":1,"transform":0,"focused":false,"activeWorkspace":{"address":"3","id":3,"type":"normal","name":"3"},"specialWorkspace":{"address":"special:magic","type":"special","name":"special:magic"}},
 {"id":2,"name":"eDP-1","width":1600,"height":1000,"x":0,"y":0,"scale":2.00,"transform":0,"focused":true,"activeWorkspace":{"address":"1","id":1,"type":"normal","name":"1"},"specialWorkspace":{"address":"","type":"","name":""}},
 {"id":4,"name":"DP-2","width":800,"height":1280,"x":800,"y":0,"scale":1.25,"transform":3,"focused":false,"activeWorkspace":{"address":"2","id":2,"type":"normal","name":"2"},"specialWorkspace":{"address":"","type":"","name":""}}]`

// win is one window of Hyprland 0.57. more overrides fields by coming later in the object.
func win(address int, title, workspace string, monitor int, box string, more string) string {
	if more != "" {
		more = "," + more
	}
	return fmt.Sprintf(`{"address":"0x%x","mapped":true,"hidden":false,"visible":true,"acceptsInput":true,%s,
	 "workspace":{"address":"x","id":1,"type":"normal","name":%q},"floating":false,"monitor":%d,"class":"app","title":%q,"pid":%d,
	 "xwayland":false,"pinned":false,"fullscreen":0,"grouped":[],"focusHistoryID":3%s}`, address, box, workspace, monitor, title, 100+address, more)
}

const covered = `"visible":false,"acceptsInput":false`

var clients57 = "[" + strings.Join([]string{
	win(0xa1, "Left", "1", 2, `"at":[21,21],"size":[373,458]`, ""),
	win(0xa2, "Right", "1", 2, `"at":[406,21],"size":[373,458]`, `"floating":true`),
	win(0xa3, "Behind in the group", "1", 2, `"at":[406,21],"size":[373,458]`, covered),
	win(0xa4, "Hidden workspace", "7", 2, `"at":[21,21],"size":[758,458]`, ""),
	win(0xa5, "Under the special one", "3", 1, `"at":[-1003,21],"size":[982,726]`, ""),
	win(0xa6, "Special", "special:magic", 1, `"at":[-900,200],"size":[420,300]`, ""),
	win(0xa7, "Closed special", "special:other", 1, `"at":[-900,200],"size":[420,300]`, ""),
	win(0xa8, "On its side", "2", 4, `"at":[1700,21],"size":[100,500]`, `"xwayland":true`),
	win(0xa9, "Scrolled away", "1", 2, `"at":[821,21],"size":[373,458]`, ""),
	win(0xaa, "Floats over the edge", "1", 2, `"at":[821,21],"size":[373,458]`, `"floating":true`),
	win(0xab, "Not there yet", "1", 2, `"at":[0,0],"size":[0,0]`, `"mapped":false`),
	win(0xac, "No monitor", "1", -1, `"at":[21,21],"size":[373,458]`, ""),
}, ",") + "]"

// hypr is a Hyprland behind a socket.
type hypr struct {
	mu       sync.Mutex
	replies  map[string]string
	dispatch func(command string) string
	sent     []string // what was dispatched
}

func (h *hypr) set(request, reply string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.replies[request] = reply
}

func (h *hypr) dispatched() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { h.sent = nil }()
	return h.sent
}

func serve(t *testing.T) (*hypr, *Client) {
	t.Helper()
	h := &hypr{replies: map[string]string{
		"j/version": `{"branch":"v0.57.2","version":"0.57.2"}`, "j/clients": clients57, "j/monitors": monitors57,
		"j/activewindow": `{"address":"0xa1"}`,
	}, dispatch: func(string) string { return "ok" }}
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
			buf := make([]byte, 4096)
			n, _ := conn.Read(buf)
			request := string(buf[:n])
			h.mu.Lock()
			reply, ok := h.replies[request]
			if command, is := strings.CutPrefix(request, "dispatch "); is {
				h.sent = append(h.sent, command)
				reply = h.dispatch(command)
			} else if !ok {
				reply = "unknown request"
			}
			h.mu.Unlock()
			conn.Write([]byte(reply))
			conn.Close()
		}
	}()
	return h, &Client{Socket: path}
}

func bounds(ws []desktop.Window) map[string]desktop.Rect {
	out := map[string]desktop.Rect{}
	for _, w := range ws {
		out[w.Title] = w.Bounds
	}
	return out
}

func TestList(t *testing.T) {
	ctx := context.Background()
	_, c := serve(t)
	ws, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]desktop.Rect{
		"Left": {X: 21, Y: 21, W: 373, H: 458}, "Right": {X: 406, Y: 21, W: 373, H: 458},
		"Behind in the group": {}, "Hidden workspace": {},
		"Under the special one": {X: -1003, Y: 21, W: 982, H: 726}, "Special": {X: -900, Y: 200, W: 420, H: 300}, "Closed special": {},
		// 800x1280 on its side at scale 1.25 is 1024x640, so it ends at 1824.
		"On its side": {X: 1700, Y: 21, W: 100, H: 500},
		// Its coordinates are those of DP-2, which shows something else.
		"Scrolled away": {}, "Floats over the edge": {X: 821, Y: 21, W: 373, H: 458}, "No monitor": {},
	}
	if got := bounds(ws); !reflect.DeepEqual(got, want) {
		t.Errorf("bounds:\n got %v\nwant %v", got, want)
	}
	if w := ws[0]; w != (desktop.Window{ID: "hyprland:0xa1.261", AppID: "app", Title: "Left", PID: 261, Workspace: "1", Output: "eDP-1", Focused: true, Bounds: want["Left"]}) {
		t.Errorf("%+v", w)
	}
	if !ws[1].Floating || ws[1].Focused || ws[7].Output != "DP-2" {
		t.Errorf("%+v %+v", ws[1], ws[7])
	}
	if w, ok, err := c.Focused(ctx); !ok || err != nil || w.Title != "Left" {
		t.Errorf("focused %+v, %v, %v", w, ok, err)
	}
	if o, err := c.FocusedOutput(ctx); o != "eDP-1" || err != nil {
		t.Errorf("focused output %q, %v", o, err)
	}
}

func TestNothingFocused(t *testing.T) {
	h, c := serve(t)
	h.set("j/activewindow", "{}") // on an empty workspace
	if w, ok, err := c.Focused(context.Background()); ok || err != nil {
		t.Errorf("%+v, %v", w, err)
	}
	h.set("j/clients", "[]")
	if ws, err := c.List(context.Background()); err != nil || ws == nil || len(ws) != 0 {
		t.Errorf("%v, %v", ws, err)
	}
}

// Hyprland 0.53 and 0.54 have no "visible" and name a workspace by id and name only.
func TestBeforeVisible(t *testing.T) {
	h, c := serve(t)
	old := func(address int, title, more string) string {
		s := win(address, title, "1", 2, `"at":[21,21],"size":[373,458]`, more)
		return strings.Replace(s, `"visible":true,"acceptsInput":true,`, "", 1)
	}
	h.set("j/version", `{"version":"0.53.3"}`)
	h.set("j/activewindow", `{"address":"0xa1"}`)
	list := func(full string) map[string]bool {
		h.set("j/clients", "["+strings.Join([]string{
			old(0xa1, "Focused", ""), old(0xa2, "Full", full), old(0xa3, "Group", `"hidden":true`),
			old(0xa4, "Tiled", ""), old(0xa5, "Pinned", `"pinned":true,"floating":true`),
		}, ",")+"]")
		ws, err := c.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for title, b := range bounds(ws) {
			seen[title] = !b.Empty()
		}
		return seen
	}
	if got, want := list(""), map[string]bool{"Focused": true, "Full": true, "Group": false, "Tiled": true, "Pinned": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("no full screen: %v", got)
	}
	for _, full := range []string{`"fullscreen":1`, `"fullscreen":2`} {
		if got, want := list(full), map[string]bool{"Focused": true, "Full": true, "Group": false, "Tiled": false, "Pinned": true}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v", full, got)
		}
	}
}

func TestFocus(t *testing.T) {
	ctx := context.Background()
	h, c := serve(t)
	const lua, words = `hl.dsp.focus({ window = "address:0xa2" })`, "focuswindow address:0xa2"
	focuses := func(command string) string {
		h.replies["j/activewindow"] = `{"address":"0xa2"}`
		return "ok"
	}

	h.dispatch = focuses
	if err := c.Focus(ctx, "hyprland:0xa2.262"); err != nil {
		t.Error(err)
	}
	if got := h.dispatched(); !reflect.DeepEqual(got, []string{lua}) {
		t.Errorf("with Lua: %q", got)
	}

	// Before 0.55, and with the old configuration until 0.57.
	h.set("j/activewindow", `{"address":"0xa1"}`)
	h.dispatch = func(command string) string {
		if command != words {
			return "Invalid dispatcher"
		}
		return focuses(command)
	}
	if err := c.Focus(ctx, "hyprland:0xa2.262"); err != nil {
		t.Error(err)
	}
	if got := h.dispatched(); !reflect.DeepEqual(got, []string{lua, words}) {
		t.Errorf("with words: %q", got)
	}

	// A layer that had the keyboard to itself lets go of it only after the first request.
	h.set("j/activewindow", `{"address":"0xa1"}`)
	asked := 0
	h.dispatch = func(command string) string {
		if asked++; asked == 1 {
			return "ok"
		}
		return focuses(command)
	}
	if err := c.Focus(ctx, "hyprland:0xa2.262"); err != nil || asked != 2 {
		t.Errorf("asked %d times: %v", asked, err)
	}

	for reply, want := range map[string]string{
		"ok": "did not take focus", "warning: hl.focus: window not found": "window not found", "": "no answer",
	} {
		h.set("j/activewindow", `{"address":"0xa1"}`)
		h.dispatch = func(string) string { return reply }
		if err := c.Focus(ctx, "hyprland:0xa2.262"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", reply, err)
		}
	}
}

// A dispatch is code to Hyprland, so nothing but a window's own address may get there.
func TestFocusSendsAddressesOnly(t *testing.T) {
	h, c := serve(t)
	for _, id := range []string{
		"", "0xa2", "sway:2", "hyprland:", "hyprland:0xa2", "hyprland:a2.262", "hyprland:0xA2.262", "hyprland:0xa2.262 ;",
		`hyprland:0xa2" }) os.execute("x") --.262`, "hyprland:0xa2.262\n", "hyprland:0x11111111111111111.1",
		"hyprland:0xa2.999", // the address is there, but it is another program's by now
		"hyprland:0xff.355",
	} {
		id := strings.TrimSuffix(id, "\n") + map[bool]string{true: "\nx"}[strings.HasSuffix(id, "\n")]
		if err := c.Focus(context.Background(), id); err == nil {
			t.Errorf("%q: no error", id)
		}
		if got := h.dispatched(); got != nil {
			t.Errorf("%q: dispatched %q", id, got)
		}
	}
	h.set("j/clients", `[{"address":"0xa2\" }) os.exit() --","mapped":true,"pid":1}]`)
	ws, err := c.List(context.Background())
	if err != nil || len(ws) != 1 {
		t.Fatal(ws, err)
	}
	if err := c.Focus(context.Background(), ws[0].ID); err == nil || h.dispatched() != nil {
		t.Error("an address that is code was sent")
	}
}

func TestVersions(t *testing.T) {
	h, c := serve(t)
	for version, ok := range map[string]bool{
		"0.53.0": true, "0.57.2": true, "1.0.0": true, "v0.60.1": true, "unknown": true, "": true,
		"0.52.2": false, "0.41.2": false,
	} {
		h.set("j/version", fmt.Sprintf(`{"version":%q}`, version))
		_, err := c.List(context.Background())
		if ok != (err == nil) || !ok && !errors.Is(err, ErrTooOld) {
			t.Errorf("%s: %v", version, err)
		}
	}
}

func TestBadReplies(t *testing.T) {
	ctx := context.Background()
	for _, request := range []string{"j/version", "j/clients", "j/monitors", "j/activewindow"} {
		h, c := serve(t)
		h.set(request, "unknown request")
		if _, err := c.List(ctx); err == nil {
			t.Errorf("%s: no error", request)
		}
	}
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	if _, _, err := (&Client{}).Focused(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a signature: %v", err)
	}
	if _, err := (&Client{Socket: "/nonexistent/s"}).List(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a dead socket: %v", err)
	}
	for signature, want := range map[string]string{"abc_1_2": "/run/hypr/abc_1_2/.socket.sock", "": "", "..": "", ".": "", "../x": "", "a/b": ""} {
		if got := SocketPath("/run", signature); got != want {
			t.Errorf("%q: %q", signature, got)
		}
	}
}

// refused draws what Hyprland gives instead of the screen: one line of white text in the middle.
func refused(w, h int, line image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	line = line.Add(image.Pt((w-line.Dx())/2, (h-line.Dy())/2))
	for y := line.Min.Y; y < line.Max.Y; y++ {
		for x := line.Min.X; x < line.Max.X; x += 3 {
			img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			img.SetRGBA(x+1, y, color.RGBA{198, 116, 36, 255}) // smoothed for subpixels, as on 0.53
		}
	}
	return img
}

func TestLooksRefused(t *testing.T) {
	line := image.Rect(0, 0, 330, 24)
	dot := func(c color.RGBA, x, y int) *image.RGBA {
		img := refused(1600, 1000, line)
		img.SetRGBA(x, y, c)
		return img
	}
	white := color.RGBA{255, 255, 255, 255}
	colored := refused(1600, 1000, line)
	for i := range colored.Pix {
		if i%4 == 0 {
			colored.Pix[i] /= 2
		}
	}
	for name, tt := range map[string]struct {
		img  *image.RGBA
		want bool
	}{
		"refused":             {refused(1600, 1000, line), true},
		"on its side":         {refused(1000, 1600, image.Rect(0, 0, 24, 330)), true},
		"part of an image":    {refused(1600, 1000, line).SubImage(image.Rect(100, 100, 1500, 900)).(*image.RGBA), true},
		"nothing":             {nil, false},
		"a black screen":      {refused(1600, 1000, image.Rectangle{}), false},
		"a clock in a corner": {dot(white, 1500, 20), false},
		"a line in color":     {colored, false},
		"a window":            {refused(1600, 1000, image.Rect(0, 0, 400, 300)), false},
		"a long line":         {refused(1600, 1000, image.Rect(0, 0, 1200, 24)), false},
	} {
		if got := looksRefused(tt.img); got != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestCheckCapture(t *testing.T) {
	const option = "j/getoption ecosystem:enforce_permissions"
	black := desktop.Capture{Image: refused(1600, 1000, image.Rect(0, 0, 330, 24))}
	screen := desktop.Capture{Image: refused(1600, 1000, image.Rect(0, 0, 400, 300))}
	late := fmt.Errorf("wayland: %w", os.ErrDeadlineExceeded)
	broken := errors.New("wayland: no output")
	over, cancel := context.WithCancel(context.Background())
	cancel() // a capture that nobody answered has used up its caller's time

	h, c := serve(t)
	for on, replies := range map[bool][]string{
		true:  {`{"option":"x","int":1,"set":true}`, `{"option":"x","bool":true,"set":true}`},
		false: {`{"option":"x","int":0,"set":false}`, `{"option":"x","bool":false,"set":false}`},
	} {
		for _, reply := range replies {
			h.set(option, reply)
			check := func(what string, got desktop.Capture, err, want error) {
				t.Helper()
				if have := c.CheckCapture(over, got, err); !errors.Is(have, want) || want == nil && have != nil {
					t.Errorf("%s, enforced %v: %v, want %v", what, on, have, want)
				}
			}
			check("the screen", screen, nil, nil)
			check("another error", desktop.Capture{}, broken, broken)
			check("no answer", desktop.Capture{}, late, os.ErrDeadlineExceeded)
			if on {
				check("a refusal", black, nil, ErrCaptureRefused)
				check("no answer", desktop.Capture{}, late, ErrCaptureAsked)
			} else {
				check("a black screen", black, nil, nil)
				if err := c.CheckCapture(over, desktop.Capture{}, late); errors.Is(err, ErrCaptureAsked) {
					t.Errorf("a slow capture blamed on permissions: %v", err)
				}
			}
		}
	}
	// A picture like that must not pass as the screen because Hyprland can't be asked.
	h.set(option, "unknown request")
	if err := c.CheckCapture(over, black, nil); !errors.Is(err, ErrCaptureRefused) {
		t.Errorf("unknown setting: %v", err)
	}
}

func TestCapturesUpright(t *testing.T) {
	h, c := serve(t)
	for version, want := range map[string]bool{"0.53.3": false, "0.56.2": false, "0.57.0": true, "0.58.1": true, "1.0.0": true, "unknown": true} {
		h.set("j/version", fmt.Sprintf(`{"version":%q}`, version))
		if got := c.CapturesUpright(t.Context()); got != want {
			t.Errorf("%s: %v", version, got)
		}
	}
}
