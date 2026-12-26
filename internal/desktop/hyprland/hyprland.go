// Package hyprland implements desktop.Windows over Hyprland's request socket: one text request per
// connection, answered in JSON or in a word.
package hyprland

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/desktop"
)

var (
	// ErrUnavailable means there is no socket to ask (not running under Hyprland).
	ErrUnavailable = errors.New("hyprland: IPC unavailable (HYPRLAND_INSTANCE_SIGNATURE unset or its socket unreachable)")
	// ErrTooOld means a Hyprland from before the versions fazai is tested with.
	ErrTooOld = fmt.Errorf("fazai needs Hyprland %d.%d or newer to list and focus windows; use screenshots and the pointer, or update Hyprland", minMajor, minMinor)
)

// The oldest version tested: Ubuntu 26.04 has it.
const (
	minMajor = 0
	minMinor = 53
	maxReply = 32 << 20
)

// Client talks to Hyprland. The zero value finds the socket by $HYPRLAND_INSTANCE_SIGNATURE.
type Client struct {
	Socket string // overrides the environment
}

var _ desktop.Windows = (*Client)(nil)

// SocketPath is where the Hyprland with this instance signature listens, or "" for a signature that
// isn't a plain name.
func SocketPath(runtimeDir, signature string) string {
	if runtimeDir == "" || signature == "" || signature == "." || signature == ".." || strings.ContainsRune(signature, '/') {
		return ""
	}
	return filepath.Join(runtimeDir, "hypr", signature, ".socket.sock")
}

func (c *Client) socket() string {
	if c != nil && c.Socket != "" {
		return c.Socket
	}
	return SocketPath(os.Getenv("XDG_RUNTIME_DIR"), strings.TrimSpace(os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")))
}

// call sends one request. Hyprland waits for it on its main thread as soon as the connection is
// there, so nothing may come between the two.
func (c *Client) call(ctx context.Context, request string) ([]byte, error) {
	path := c.socket()
	if path == "" {
		return nil, ErrUnavailable
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)
	if _, err := io.WriteString(conn, request); err != nil {
		return nil, fmt.Errorf("hyprland: request: %w", err)
	}
	reply, err := io.ReadAll(io.LimitReader(conn, maxReply))
	if err != nil {
		return nil, fmt.Errorf("hyprland: reply: %w", err)
	}
	return reply, nil
}

func (c *Client) get(ctx context.Context, what string, out any) error {
	reply, err := c.call(ctx, "j/"+what)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(reply, out); err != nil {
		return fmt.Errorf("hyprland: reply about %s: %w", what, err)
	}
	return nil
}

// checkVersion refuses a Hyprland from before minMinor, whose answers nobody has compared with what
// this package expects. A version that can't be read, as of a build from git, passes.
func (c *Client) checkVersion(ctx context.Context) error {
	major, minor, known, err := c.version(ctx)
	if err != nil {
		return err
	}
	if known && (major < minMajor || major == minMajor && minor < minMinor) {
		return fmt.Errorf("%w (this is %d.%d)", ErrTooOld, major, minor)
	}
	return nil
}

func (c *Client) version(ctx context.Context) (major, minor int, known bool, err error) {
	var v struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "version", &v); err != nil {
		return 0, 0, false, err
	}
	n, _ := fmt.Sscanf(strings.TrimPrefix(v.Version, "v"), "%d.%d", &major, &minor)
	return major, minor, n == 2, nil
}

// CapturesUpright reports whether this Hyprland gives the picture of a rotated monitor the way it
// is seen, as since 0.57, or the way it lies in the monitor's memory. At 180 degrees the picture's
// size wouldn't tell. A version that can't be read is taken for a new one.
func (c *Client) CapturesUpright(ctx context.Context) bool {
	major, minor, known, err := c.version(ctx)
	return err != nil || !known || major > 0 || minor >= 57
}

type workspace struct {
	Name string `json:"name"`
}

type client struct {
	Address    string     `json:"address"`
	Mapped     bool       `json:"mapped"`
	Hidden     bool       `json:"hidden"`
	Visible    *bool      `json:"visible"`      // since 0.55, and true on a hidden workspace too
	Accepts    *bool      `json:"acceptsInput"` // since 0.55
	At         [2]float64 `json:"at"`           // the application's part, without Hyprland's border
	Size       [2]float64 `json:"size"`
	Workspace  workspace  `json:"workspace"`
	Floating   bool       `json:"floating"`
	Pinned     bool       `json:"pinned"`
	Fullscreen int        `json:"fullscreen"` // 0 none, 1 maximized, 2 full screen
	Monitor    int        `json:"monitor"`
	Class      string     `json:"class"`
	Title      string     `json:"title"`
	PID        int        `json:"pid"`
}

type monitor struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	X         float64   `json:"x"`
	Y         float64   `json:"y"`
	Width     float64   `json:"width"` // in pixels, before the rotation
	Height    float64   `json:"height"`
	Scale     float64   `json:"scale"`
	Transform int       `json:"transform"`
	Focused   bool      `json:"focused"`
	Active    workspace `json:"activeWorkspace"`
	Special   workspace `json:"specialWorkspace"` // open over the active one, or without a name
}

func (m *monitor) logical() desktop.Rect {
	w, h := m.Width, m.Height
	if m.Transform%2 == 1 { // 90 and 270 degrees, flipped or not
		w, h = h, w
	}
	if m.Scale > 0 {
		w, h = w/m.Scale, h/m.Scale
	}
	return desktop.Rect{X: m.X, Y: m.Y, W: w, H: h}
}

func (m *monitor) shows(w workspace) bool {
	return w.Name != "" && (w.Name == m.Active.Name || w.Name == m.Special.Name)
}

// List returns every window with its workspace and output. Bounds is the application's part of the
// window and is empty while the window can't be seen: on a hidden or closed special workspace,
// behind another one of its group, behind a full-screen window or scrolled off its monitor.
func (c *Client) List(ctx context.Context) ([]desktop.Window, error) {
	if err := c.checkVersion(ctx); err != nil {
		return nil, err
	}
	return c.list(ctx)
}

func (c *Client) list(ctx context.Context) ([]desktop.Window, error) {
	var (
		clients  []client
		monitors []monitor
		active   struct {
			Address string `json:"address"`
		}
	)
	if err := c.get(ctx, "clients", &clients); err != nil {
		return nil, err
	}
	if err := c.get(ctx, "monitors", &monitors); err != nil {
		return nil, err
	}
	if err := c.get(ctx, "activewindow", &active); err != nil {
		return nil, err
	}
	return windows(clients, monitors, active.Address), nil
}

func windows(clients []client, monitors []monitor, active string) []desktop.Window {
	byID := map[int]*monitor{}
	for i := range monitors {
		byID[monitors[i].ID] = &monitors[i]
	}
	full := map[string]bool{} // the workspaces with a full-screen or maximized window
	for _, w := range clients {
		full[w.Workspace.Name] = full[w.Workspace.Name] || w.Mapped && w.Fullscreen > 0
	}
	out := []desktop.Window{}
	for _, w := range clients {
		if !w.Mapped {
			continue // closed, or not shown yet
		}
		d := desktop.Window{ID: windowID(w), AppID: w.Class, Title: w.Title, PID: w.PID,
			Workspace: w.Workspace.Name, Floating: w.Floating, Focused: active != "" && w.Address == active}
		seen := !w.Hidden
		if w.Visible != nil {
			seen = seen && *w.Visible && (w.Accepts == nil || *w.Accepts)
		} else if full[w.Workspace.Name] {
			// Before 0.55 nothing says that a full-screen window covers this one.
			seen = seen && (w.Fullscreen > 0 || w.Pinned || d.Focused)
		}
		bounds := desktop.Rect{X: w.At[0], Y: w.At[1], W: w.Size[0], H: w.Size[1]}
		if m := byID[w.Monitor]; m != nil {
			d.Output = m.Name
			// A tiled window is drawn on its own monitor only. Past the edge its coordinates are
			// those of another monitor, where something else is.
			if seen && m.shows(w.Workspace) && (w.Floating || overlap(bounds, m.logical())) {
				d.Bounds = bounds
			}
		}
		out = append(out, d)
	}
	return out
}

func overlap(a, b desktop.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// Focused returns the focused window.
func (c *Client) Focused(ctx context.Context) (desktop.Window, bool, error) {
	ws, err := c.List(ctx)
	if err != nil {
		return desktop.Window{}, false, err
	}
	w, ok := focused(ws)
	return w, ok, nil
}

func focused(ws []desktop.Window) (desktop.Window, bool) {
	for _, w := range ws {
		if w.Focused {
			return w, true
		}
	}
	return desktop.Window{}, false
}

// FocusedOutput names the output with keyboard focus.
func (c *Client) FocusedOutput(ctx context.Context) (string, error) {
	var monitors []monitor
	if err := c.get(ctx, "monitors", &monitors); err != nil {
		return "", err
	}
	for _, m := range monitors {
		if m.Focused {
			return m.Name, nil
		}
	}
	return "", nil
}

// Focus focuses a window by the id List gave it, wherever it is, and waits until Hyprland reports
// it focused.
func (c *Client) Focus(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	address, err := parseID(id)
	if err != nil {
		return err
	}
	ws, err := c.List(ctx)
	if err != nil {
		return err
	}
	// An address is where the window lies in Hyprland's memory, and another one can get it later.
	// The process id in our id tells them apart.
	there := false
	for _, w := range ws {
		there = there || w.ID == id
	}
	if !there {
		return fmt.Errorf("hyprland: focus %s: no such window", id)
	}
	took := false
	for i := 0; i < 30; i++ {
		// Hyprland says ok and does nothing while a layer has the keyboard to itself, and one of
		// fazai's own may just be letting go of it. So ask again.
		if i%10 == 0 && !took {
			if err := c.dispatchFocus(ctx, address); err != nil {
				return fmt.Errorf("hyprland: focus %s: %w", id, err)
			}
		}
		if ws, err := c.list(ctx); err == nil {
			w, ok := focused(ws)
			took = ok && w.ID == id
			// A tab that was behind counts as covered for a moment more, and would have no bounds.
			if took && !w.Bounds.Empty() {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	if took {
		return nil
	}
	return fmt.Errorf("hyprland: window %s did not take focus. A launcher, a lock screen or another program on top may be holding the keyboard", id)
}

// dispatchFocus asks in Lua, as every Hyprland since 0.57 wants it and 0.55 and 0.56 with a Lua
// configuration. The others know no dispatcher of that name, say so, and get the old words. Both
// are code to Hyprland: only an address parseID took apart goes in, never a title or a class.
func (c *Client) dispatchFocus(ctx context.Context, address uint64) error {
	reply, err := c.call(ctx, fmt.Sprintf(`dispatch hl.dsp.focus({ window = "address:0x%x" })`, address))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(reply)) == "Invalid dispatcher" {
		if reply, err = c.call(ctx, fmt.Sprintf("dispatch focuswindow address:0x%x", address)); err != nil {
			return err
		}
	}
	if s := strings.TrimSpace(string(reply)); s != "ok" {
		if s == "" {
			s = "no answer"
		}
		return errors.New(s)
	}
	return nil
}

func windowID(w client) string { return "hyprland:" + w.Address + "." + strconv.Itoa(w.PID) }

var idForm = regexp.MustCompile(`^hyprland:0x([0-9a-f]{1,16})\.-?[0-9]+$`)

func parseID(id string) (uint64, error) {
	m := idForm.FindStringSubmatch(id)
	if m == nil {
		return 0, fmt.Errorf("hyprland: not a Hyprland window id: %q", id)
	}
	return strconv.ParseUint(m[1], 16, 64)
}
