package voice

import (
	"context"
	"errors"

	"github.com/nathabonfim59/fazai/internal/core"
)

// View is what a settings page shows of the chosen engine.
type View struct {
	Engine core.SpeakEngine // SpeakNone while nothing is shown

	Looking       bool // the engine is being asked
	Looked        bool // it has answered at least once since it was chosen
	Problem       string
	NotDownloaded bool // the local model's download is all that is missing
	Downloaded    bool
	Voices        []Voice
	Hidden        int

	Downloading bool
	Cancelling  bool
	Done, Total int64
	Removing    bool
	ModelErr    string // why the last download or removal failed

	Testing string // the language being tested, "" when none is
	TestErr string // why the last test failed
	TestOf  string // the language TestErr is about
}

// Ready reports whether a test can be heard.
func (v View) Ready() bool { return v.Looked && v.Problem == "" && !v.NotDownloaded }

// Panel is the state behind the voice settings, without widgets. Its methods belong to the UI's
// thread; the host's work runs on goroutines that report back through post.
type Panel struct {
	host    Host
	post    func(func()) bool
	changed func()

	ctx    context.Context
	cancel context.CancelFunc

	v          View
	look       int // counts looks, so that a late answer of an older one is dropped
	stopLook   context.CancelFunc
	stopTest   context.CancelFunc
	stopLoader context.CancelFunc
}

// NewPanel returns a panel that asks nothing of h until Show. changed runs on the UI's thread
// after every change that didn't come from a call of its own.
func NewPanel(h Host, post func(func()) bool, changed func()) *Panel {
	p := &Panel{host: h, post: post, changed: changed}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	return p
}

// View returns the current state. Its slices are read-only.
func (p *Panel) View() View { return p.v }

// Show makes engine the one on screen. Nothing is asked again while it stays the same.
// SpeakNone shows, and asks, nothing.
func (p *Panel) Show(engine core.SpeakEngine) {
	if engine == p.v.Engine || p.ctx.Err() != nil {
		return
	}
	p.StopTest()
	p.dropLook()
	// A download goes on; the user asked for it and can come back to it.
	p.v = View{Engine: engine, Downloading: p.v.Downloading, Cancelling: p.v.Cancelling,
		Done: p.v.Done, Total: p.v.Total, Removing: p.v.Removing, Testing: p.v.Testing}
	p.Look()
}

func (p *Panel) dropLook() {
	p.look++
	if p.stopLook != nil {
		p.stopLook()
		p.stopLook = nil
	}
	p.v.Looking = false
}

// Look asks the engine again what it can do.
func (p *Panel) Look() {
	engine := p.v.Engine
	if engine == core.SpeakNone || p.ctx.Err() != nil {
		return
	}
	p.dropLook()
	p.v.Looking = true
	look := p.look
	ctx, cancel := context.WithCancel(p.ctx)
	p.stopLook = cancel
	go func() {
		defer cancel()
		err := p.host.Status(ctx, engine)
		downloaded := engine == core.SpeakLocal && p.host.Downloaded(ctx)
		var voices []Voice
		hidden := 0
		if err == nil {
			voices, hidden, err = p.host.Voices(ctx, engine)
		}
		p.report(func() {
			if look != p.look {
				return
			}
			p.stopLook = nil
			p.v.Looking, p.v.Looked = false, true
			p.v.Voices, p.v.Hidden, p.v.Downloaded = voices, hidden, downloaded
			p.v.Problem, p.v.NotDownloaded = "", errors.Is(err, ErrNotDownloaded)
			if err != nil && !p.v.NotDownloaded {
				p.v.Problem = err.Error()
			}
		})
	}()
}

// report runs apply on the UI's thread, unless the panel was closed.
func (p *Panel) report(apply func()) {
	p.post(func() {
		if p.ctx.Err() != nil {
			return
		}
		apply()
		p.changed()
	})
}

// Download gets the local model. Only the user's own press may call it.
func (p *Panel) Download() {
	if p.v.Downloading || p.v.Removing || p.ctx.Err() != nil {
		return
	}
	p.v.Downloading, p.v.Done, p.v.Total, p.v.ModelErr = true, 0, p.host.Model().Size, ""
	ctx, cancel := context.WithCancel(p.ctx)
	p.stopLoader = cancel
	go func() {
		defer cancel()
		err := p.host.Download(ctx, func(done, total int64) {
			p.report(func() { p.v.Done, p.v.Total = done, total })
		})
		cancelled := ctx.Err() != nil
		p.report(func() {
			p.stopLoader = nil
			p.v.Downloading, p.v.Cancelling = false, false
			switch {
			case err == nil:
				p.v.Downloaded, p.v.NotDownloaded = true, false
			case !cancelled:
				p.v.ModelErr = err.Error()
			}
			p.lookAtModel()
		})
	}()
}

// CancelDownload ends a download. What was already fetched is the host's to clean up.
func (p *Panel) CancelDownload() {
	if p.stopLoader != nil && !p.v.Cancelling {
		p.v.Cancelling = true
		p.stopLoader()
	}
}

// Remove deletes the local model.
func (p *Panel) Remove() {
	if p.v.Downloading || p.v.Removing || p.ctx.Err() != nil {
		return
	}
	p.StopTest()
	p.v.Removing, p.v.ModelErr = true, ""
	go func() {
		err := p.host.Remove(p.ctx)
		p.report(func() {
			p.v.Removing = false
			if err != nil {
				p.v.ModelErr = err.Error()
			} else {
				p.v.Downloaded, p.v.NotDownloaded = false, true
			}
			p.lookAtModel()
		})
	}()
}

func (p *Panel) lookAtModel() {
	if p.v.Engine == core.SpeakLocal {
		p.Look()
	}
}

// Test says l, or does nothing while another test is still heard.
func (p *Panel) Test(l Line) {
	if p.v.Testing != "" || p.ctx.Err() != nil {
		return
	}
	p.v.Testing, p.v.TestErr = l.Lang, ""
	ctx, cancel := context.WithCancel(p.ctx)
	p.stopTest = cancel
	go func() {
		defer cancel()
		err := p.host.Test(ctx, l)
		stopped := ctx.Err() != nil
		p.report(func() {
			p.v.Testing, p.stopTest = "", nil
			// The engine may have been changed meanwhile; its error is about the other one.
			if err != nil && !stopped && p.v.Engine == l.Engine {
				p.v.TestErr, p.v.TestOf = err.Error(), l.Lang
			}
		})
	}()
}

// StopTest silences the test. Testing stays set until the host says that it ended.
func (p *Panel) StopTest() {
	if p.stopTest != nil {
		p.stopTest()
	}
}

// Close ends everything for good, a download too.
func (p *Panel) Close() { p.cancel() }
