package orchestrator

import (
	"strings"
)

// Notice shows one line in the capsule. It does nothing once the controller closed.
func (c *Controller) Notice(text string) {
	text = strings.TrimSpace(text)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || text == "" {
		return
	}
	c.noticeLocked(text)
}

// SubmitIfIdle is Submit that says whether the turn started, for a caller that must know: a plugin
// asking on behalf of something the user did in its view.
func (c *Controller) SubmitIfIdle(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.submitLocked(text)
}
