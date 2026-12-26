package webkit

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// read answers a request with a file of the page's, off the main thread. Each piece waits until
// WebKit has the one before, so a large file is never held whole.
func (v *View) read(web Web, task uint64, o page.Options, name, span string, gone <-chan struct{}) {
	select {
	case v.reads <- struct{}{}:
		defer func() { <-v.reads }()
	case <-gone:
		return
	}
	// do runs fn on the main thread while the request is wanted, and reports what it said.
	do := func(fn func() bool) bool {
		said := make(chan bool, 1)
		if !o.Post(func() {
			select {
			case <-gone: // closed on this thread, so it can't happen while fn runs
				said <- false
			default:
				said <- fn()
			}
		}) {
			return false
		}
		select {
		case ok := <-said:
			return ok
		case <-gone:
			return false
		case <-v.stop:
			return false
		}
	}
	refuse := func(why error) {
		slog.Debug("webview: a page's file can't be read", "err", why)
		do(func() bool { delete(v.live, task); web.Refuse(task); return true })
	}
	f, size, err := page.OpenAsset(o.Assets, name)
	if err != nil {
		refuse(err)
		return
	}
	defer f.Close()
	from, n, status := part(span, size)
	h := page.Headers(page.TypeOf(name))
	h["Accept-Ranges"], h["Content-Length"] = "bytes", strconv.FormatInt(n, 10)
	switch status {
	case 206:
		h["Content-Range"] = fmt.Sprintf("bytes %d-%d/%d", from, from+n-1, size)
	case 416:
		h["Content-Range"] = fmt.Sprintf("bytes */%d", size)
	}
	if !do(func() bool { return web.Respond(task, status, h) }) {
		return
	}
	in := io.NewSectionReader(f, from, n)
	b := make([]byte, min(chunk, max(n, 1)))
	for sent := int64(0); sent < n; {
		k, err := in.Read(b)
		if k > 0 && !do(func() bool { return web.Data(task, b[:k]) }) {
			return
		}
		if sent += int64(k); err != nil && sent < n {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF // it became shorter meanwhile
			}
			refuse(err)
			return
		}
	}
	do(func() bool { delete(v.live, task); web.Finish(task); return true })
}

// part is what a Range header asks of size bytes. Sound and video on macOS only play when it is
// followed. What isn't a single range gets everything, as the standard allows.
func part(span string, size int64) (from, n int64, status int) {
	first, last, ok := strings.Cut(strings.TrimPrefix(span, "bytes="), "-")
	if !ok || !strings.HasPrefix(span, "bytes=") || strings.Contains(span, ",") {
		return 0, size, 200
	}
	a, erra := strconv.ParseInt(first, 10, 64)
	b, errb := strconv.ParseInt(last, 10, 64)
	switch {
	case first == "" && errb == nil && b >= 0: // the last b bytes
		if b == 0 || size == 0 {
			return 0, 0, 416
		}
		b = min(b, size)
		return size - b, b, 206
	case erra != nil || a < 0 || (last != "" && (errb != nil || b < a)):
		return 0, size, 200
	case a >= size:
		return 0, 0, 416
	case last == "":
		b = size - 1
	}
	return a, min(b, size-1) - a + 1, 206
}
