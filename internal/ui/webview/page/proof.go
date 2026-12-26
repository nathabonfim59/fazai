package page

import (
	_ "embed"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// WebView2 and WKWebView come with the system and change with it, and what closes some of their
// doors is no promise of their makers. So each engine that shows a plugin's page first gets
// proof.html, a page of fazai's that tries the doors. Only when it finds them closed does the
// plugin's page follow; a door that opens turns pages off until fazai starts again.

//go:embed proof.html
var proofPage string

const (
	// proofTime is how long the check may take, the engine's start included.
	proofTime = 30 * time.Second
	// answerTime is how long a page may leave a call unanswered before it counts as hung.
	answerTime = 4 * time.Second
)

type proof struct{ since time.Time }

var refused struct {
	mu  sync.Mutex
	why string
}

// Refused is why no page may be shown until fazai starts again, or "".
func Refused() string {
	refused.mu.Lock()
	defer refused.mu.Unlock()
	return refused.why
}

func refuse(why string) {
	refused.mu.Lock()
	defer refused.mu.Unlock()
	if refused.why == "" {
		refused.why = why
	}
}

// proved takes the check's answer: the doors it found open.
func (c *Core) proved(s string) {
	var r struct {
		Open []string `json:"open"`
		Done bool     `json:"done"`
	}
	if err := json.Unmarshal([]byte(s), &r); err != nil || !r.Done {
		r.Open = append(r.Open, "an answer that isn't the check's")
	}
	if len(r.Open) > 0 {
		c.RefuseAll("a page could get out of its sandbox here (" + strings.Join(r.Open, ", ") + ")")
		return
	}
	c.proof = nil
	c.Start()
}

// RefuseAll ends this page and turns pages off until fazai starts again.
func (c *Core) RefuseAll(why string) {
	slog.Error("webview: pages are off", "why", why)
	refuse(why)
	c.set(Failed)
	c.e.End()
}

// Tick looks after a page whose engine doesn't say when it hangs. It is called about once a
// second, and asks the page something when nothing else is on its way.
func (c *Core) Tick(ping func()) {
	now := c.now()
	switch {
	case c.state == Failed || c.state == Flooded:
	case c.proof != nil:
		if now.Sub(c.proof.since) > proofTime {
			slog.Warn("webview: the check of the sandbox gave no answer")
			c.set(Failed)
			c.e.End()
		}
	case !c.loaded:
	case c.waiting == 0:
		c.waiting, c.asked = 1, now
		ping()
	case now.Sub(c.asked) > answerTime:
		c.Responds(false)
	}
}
