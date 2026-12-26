package plugin

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nathabonfim59/fazai/internal/ipc"
)

// Admin is what the command line can do with plugins, in the daemon or on the disk.
type Admin interface {
	All(ctx context.Context) ([]Info, error)
	Get(ctx context.Context, id string) (Info, error)
	Install(ctx context.Context, path string, link bool) (Installed, error)
	Enable(ctx context.Context, id, hash string) error
	Disable(ctx context.Context, id string) error
	Remove(ctx context.Context, id string) error
	SetFolder(ctx context.Context, id, path string, on, write bool) error
	SetSetting(ctx context.Context, id, key string, value any) error
	SetSecret(ctx context.Context, id, name, value string) error
	Send(ctx context.Context, id, text string) (string, error)
}

// Local is the Manager as an Admin.
func (m *Manager) Local() Admin { return local{m} }

type local struct{ m *Manager }

func (l local) All(context.Context) ([]Info, error) {
	out := []Info{}
	for _, p := range l.m.List() {
		i, err := l.m.details(p)
		if err != nil {
			i.Error = err.Error()
		}
		out = append(out, i)
	}
	return out, nil
}

func (l local) Get(_ context.Context, id string) (Info, error) { return l.m.Info(id) }

func (l local) Install(_ context.Context, path string, link bool) (Installed, error) {
	return l.m.Install(path, link)
}

func (l local) Enable(_ context.Context, id, hash string) error { return l.m.Enable(id, hash) }

func (l local) Disable(_ context.Context, id string) error { return l.m.SetEnabled(id, false) }

func (l local) Remove(_ context.Context, id string) error { return l.m.Remove(id) }

func (l local) SetFolder(_ context.Context, id, path string, on, write bool) error {
	return l.m.SetFolder(id, path, on, write)
}

func (l local) SetSetting(_ context.Context, id, key string, value any) error {
	return l.m.SetSetting(id, key, value)
}

func (l local) SetSecret(_ context.Context, id, name, value string) error {
	return l.m.SetSecret(id, name, value)
}

func (l local) Send(ctx context.Context, id, text string) (string, error) {
	l.m.opMu.Lock()
	started := l.m.started
	l.m.opMu.Unlock()
	if !started {
		return "", errors.New("fazai isn't running, so no plugin can answer")
	}
	return l.m.Send(ctx, id, text)
}

// params is what every plugin.* method takes; each uses the fields it needs.
type params struct {
	ID, Path, Hash, Name, Value, Text string
	Link, On, Write                   bool
	Setting                           any `json:",omitempty"` // for SetSetting; Value is text
}

// Register adds the plugin.* methods to the daemon's socket. What a command of fazai's own asks
// for through them is guarded.
func (m *Manager) Register(srv *ipc.Server) {
	l := guarded{local{m}}
	handle := func(method string, fn func(context.Context, params) (any, error)) {
		srv.Handle("plugin."+method, func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p params
			if len(raw) > 0 && json.Unmarshal(raw, &p) != nil {
				return nil, errors.New("plugin." + method + ": bad parameters")
			}
			return fn(ctx, p)
		})
	}
	handle("list", func(ctx context.Context, _ params) (any, error) { return l.All(ctx) })
	handle("get", func(ctx context.Context, p params) (any, error) { return l.Get(ctx, p.ID) })
	handle("install", func(ctx context.Context, p params) (any, error) { return l.Install(ctx, p.Path, p.Link) })
	handle("enable", func(ctx context.Context, p params) (any, error) { return nil, l.Enable(ctx, p.ID, p.Hash) })
	handle("disable", func(ctx context.Context, p params) (any, error) { return nil, l.Disable(ctx, p.ID) })
	handle("remove", func(ctx context.Context, p params) (any, error) { return nil, l.Remove(ctx, p.ID) })
	handle("folder", func(ctx context.Context, p params) (any, error) {
		return nil, l.SetFolder(ctx, p.ID, p.Path, p.On, p.Write)
	})
	handle("setting", func(ctx context.Context, p params) (any, error) {
		return nil, l.SetSetting(ctx, p.ID, p.Name, p.Setting)
	})
	handle("secret", func(ctx context.Context, p params) (any, error) {
		return nil, l.SetSecret(ctx, p.ID, p.Name, p.Value)
	})
	handle("send", func(ctx context.Context, p params) (any, error) { return l.Send(ctx, p.ID, p.Text) })
}

// Remote is a running daemon's Manager over its socket.
func Remote(c *ipc.Client) Admin { return remote{c} }

type remote struct{ c *ipc.Client }

func (r remote) All(ctx context.Context) (out []Info, err error) {
	err = r.c.Call(ctx, "plugin.list", nil, &out)
	return out, err
}

func (r remote) Get(ctx context.Context, id string) (out Info, err error) {
	err = r.c.Call(ctx, "plugin.get", params{ID: id}, &out)
	return out, err
}

func (r remote) Install(ctx context.Context, path string, link bool) (out Installed, err error) {
	err = r.c.Call(ctx, "plugin.install", params{Path: path, Link: link}, &out)
	return out, err
}

func (r remote) Enable(ctx context.Context, id, hash string) error {
	return r.c.Call(ctx, "plugin.enable", params{ID: id, Hash: hash}, nil)
}

func (r remote) Disable(ctx context.Context, id string) error {
	return r.c.Call(ctx, "plugin.disable", params{ID: id}, nil)
}

func (r remote) Remove(ctx context.Context, id string) error {
	return r.c.Call(ctx, "plugin.remove", params{ID: id}, nil)
}

func (r remote) SetFolder(ctx context.Context, id, path string, on, write bool) error {
	return r.c.Call(ctx, "plugin.folder", params{ID: id, Path: path, On: on, Write: write}, nil)
}

func (r remote) SetSetting(ctx context.Context, id, key string, value any) error {
	return r.c.Call(ctx, "plugin.setting", params{ID: id, Name: key, Setting: value}, nil)
}

func (r remote) SetSecret(ctx context.Context, id, name, value string) error {
	return r.c.Call(ctx, "plugin.secret", params{ID: id, Name: name, Value: value}, nil)
}

func (r remote) Send(ctx context.Context, id, text string) (out string, err error) {
	err = r.c.Call(ctx, "plugin.send", params{ID: id, Text: text}, &out)
	return out, err
}
