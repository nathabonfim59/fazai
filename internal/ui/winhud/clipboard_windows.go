package winhud

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

// copyTimeout bounds the wait for a program that holds the clipboard.
const copyTimeout = time.Second

var errCopying = errors.New("winhud: an earlier copy has not finished")

// copyText puts text on the clipboard and calls done on the UI thread. It waits on a thread of
// its own: another program may hold the clipboard, or own it and be slow to give it up.
func (p *winPlatform) copyText(text string, done func(error)) {
	if !p.copying.CompareAndSwap(false, true) {
		done(errCopying)
		return
	}
	go func() {
		err := winsys.WriteClipboardText(copyTimeout, windowsLines(text))
		p.copying.Store(false)
		if e := p.post(func() { done(err) }); e != nil {
			slog.Debug("winhud: the HUD closed during a copy", "err", e)
		}
	}()
}

// windowsLines ends lines as Windows' text format does.
func windowsLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}
