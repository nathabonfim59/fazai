// Package sway implements desktop.Windows over sway's IPC socket ($SWAYSOCK): the i3 protocol, one
// framed JSON request and reply per connection.
package sway

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/desktop"
)

// ErrUnavailable means SWAYSOCK is unset or unreachable (not running under sway).
var ErrUnavailable = errors.New("sway: IPC unavailable (SWAYSOCK unset or unreachable)")

// Client talks to sway. The zero value uses $SWAYSOCK.
type Client struct {
	Socket string // overrides $SWAYSOCK
}

var _ desktop.Windows = (*Client)(nil)

const (
	magic      = "i3-ipc"
	runCommand = 0
	getTree    = 4
	maxReply   = 32 << 20
	scratchpad = "__i3_scratch"
)

type rect struct {
	X, Y, Width, Height float64
}

type node struct {
	ID       int64   `json:"id"`
	Type     string  `json:"type"`
	Name     *string `json:"name"`
	Focused  bool    `json:"focused"`
	Focus    []int64 `json:"focus"` // the children, last focused first
	Nodes    []node  `json:"nodes"`
	Floating []node  `json:"floating_nodes"`
	// PID and what follows are there for windows only.
	PID     *int    `json:"pid"`
	Visible bool    `json:"visible"`
	Rect    rect    `json:"rect"`        // with borders, in layout coordinates
	Content rect    `json:"window_rect"` // the application's part, from Rect's corner
	AppID   *string `json:"app_id"`      // null for an X11 window
	X11     struct {
		Class string `json:"class"`
	} `json:"window_properties"`
}

func (n *node) name() string {
	if n.Name == nil {
		return ""
	}
	return *n.Name
}

func (n *node) isWindow() bool { return n.PID != nil }

func (c *Client) socket() string {
	if c != nil && c.Socket != "" {
		return c.Socket
	}
	return strings.TrimSpace(os.Getenv("SWAYSOCK"))
}

func (c *Client) call(ctx context.Context, kind uint32, payload string, out any) error {
	path := c.socket()
	if path == "" {
		return ErrUnavailable
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	// The header is the magic, the payload's length and the kind, in the machine's byte order.
	req := binary.NativeEndian.AppendUint32([]byte(magic), uint32(len(payload)))
	req = append(binary.NativeEndian.AppendUint32(req, kind), payload...)
	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("sway: request: %w", err)
	}
	head := make([]byte, len(magic)+8)
	if _, err := io.ReadFull(conn, head); err != nil {
		return fmt.Errorf("sway: reply: %w", err)
	}
	size := binary.NativeEndian.Uint32(head[len(magic):])
	if !bytes.HasPrefix(head, []byte(magic)) || binary.NativeEndian.Uint32(head[len(magic)+4:]) != kind || size > maxReply {
		return errors.New("sway: the reply isn't one of sway's")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(conn, body); err != nil {
		return fmt.Errorf("sway: reply: %w", err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("sway: reply: %w", err)
	}
	return nil
}

func (c *Client) tree(ctx context.Context) (*node, error) {
	var root node
	if err := c.call(ctx, getTree, "", &root); err != nil {
		return nil, err
	}
	if root.Type != "root" {
		return nil, fmt.Errorf("sway: the window tree starts with %q", root.Type)
	}
	return &root, nil
}

// List returns every window with its workspace and output. Bounds is the application's part of the
// window, without sway's borders and title, and is empty while the window can't be seen: on a
// hidden workspace, behind another tab or in the scratchpad.
func (c *Client) List(ctx context.Context) ([]desktop.Window, error) {
	root, err := c.tree(ctx)
	if err != nil {
		return nil, err
	}
	return windows(root), nil
}

func windows(root *node) []desktop.Window {
	focused := focusedWindow(root)
	out := []desktop.Window{}
	var walk func(n *node, in desktop.Window)
	walk = func(n *node, in desktop.Window) {
		switch n.Type {
		case "output":
			in.Output = n.name()
		case "workspace":
			in.Workspace = n.name()
			if in.Workspace == scratchpad {
				in.Workspace, in.Output = "scratchpad", "" // on no monitor
			}
		}
		if n.isWindow() {
			in.ID = windowID(n.ID)
			in.Title, in.PID, in.Focused = n.name(), *n.PID, n == focused
			if in.AppID = n.X11.Class; n.AppID != nil {
				in.AppID = *n.AppID
			}
			if n.Visible {
				in.Bounds = desktop.Rect{X: n.Rect.X + n.Content.X, Y: n.Rect.Y + n.Content.Y, W: n.Content.Width, H: n.Content.Height}
			}
			out = append(out, in)
			return
		}
		for i := range n.Nodes {
			walk(&n.Nodes[i], in)
		}
		// A floating group is one floating child whose windows are tiled inside it.
		in.Floating = true
		for i := range n.Floating {
			walk(&n.Floating[i], in)
		}
	}
	walk(root, desktop.Window{})
	return out
}

// focusedWindow is the window the keyboard belongs to. While a layer surface has the keyboard,
// fazai's own capsule for one, sway marks nothing as focused; the window that had it, and gets it
// back, is then found by following the focus order from the root, as niri reports it.
func focusedWindow(root *node) *node {
	var marked func(n *node) *node
	marked = func(n *node) *node {
		if n.Focused {
			return n
		}
		for _, l := range [][]node{n.Nodes, n.Floating} {
			for i := range l {
				if f := marked(&l[i]); f != nil {
					return f
				}
			}
		}
		return nil
	}
	n := marked(root)
	for f := root; n == nil && f != nil; f = f.lastFocused() {
		if f.isWindow() {
			n = f
		}
	}
	if n == nil || !n.isWindow() {
		return nil // an empty workspace, or a group of windows as a whole
	}
	return n
}

// lastFocused is the child that has, or last had, the focus.
func (n *node) lastFocused() *node {
	if len(n.Focus) == 0 {
		return nil
	}
	for _, l := range [][]node{n.Nodes, n.Floating} {
		for i := range l {
			if l[i].ID == n.Focus[0] {
				return &l[i]
			}
		}
	}
	return nil
}

// Focused returns the focused window.
func (c *Client) Focused(ctx context.Context) (desktop.Window, bool, error) {
	ws, err := c.List(ctx)
	if err != nil {
		return desktop.Window{}, false, err
	}
	for _, w := range ws {
		if w.Focused {
			return w, true, nil
		}
	}
	return desktop.Window{}, false, nil
}

// FocusedOutput names the output with keyboard focus.
func (c *Client) FocusedOutput(ctx context.Context) (string, error) {
	root, err := c.tree(ctx)
	if err != nil {
		return "", err
	}
	if o := root.lastFocused(); o != nil && o.Type == "output" {
		return o.name(), nil
	}
	return "", nil
}

// Focus focuses a window by id ("sway:<n>"), wherever it is, and waits until sway reports it
// focused.
func (c *Client) Focus(ctx context.Context, id string) error {
	n, err := parseID(id)
	if err != nil {
		return err
	}
	var replies []struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := c.call(ctx, runCommand, fmt.Sprintf("[con_id=%d] focus", n), &replies); err != nil {
		return err
	}
	if len(replies) == 0 {
		return fmt.Errorf("sway: no answer about focusing %s", id)
	}
	for _, r := range replies {
		if !r.Success {
			return fmt.Errorf("sway: focus %s: %s", id, r.Error)
		}
	}
	for i := 0; i < 15; i++ {
		if w, ok, err := c.Focused(ctx); err == nil && ok && w.ID == windowID(n) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return fmt.Errorf("sway: window %s did not take focus", id)
}

func windowID(n int64) string { return "sway:" + strconv.FormatInt(n, 10) }

func parseID(id string) (int64, error) {
	s, ok := strings.CutPrefix(strings.TrimSpace(id), "sway:")
	if !ok {
		return 0, fmt.Errorf("sway: not a sway window id: %q", id)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("sway: not a sway window id: %q", id)
	}
	return n, nil
}
