// Package page holds the rules for showing an untrusted HTML page, the same with every engine:
// WebKitGTK, WebView2 and WKWebView. The page has no network, no files but one folder's, and no
// way out but messages. An engine asks here what to answer and what to allow, and tells what
// happened; package webview has the engines.
package page

import (
	"mime"
	"path"
	"strings"
	"time"
)

const (
	Scheme = "fazai-view"
	URI    = Scheme + "://page/"

	// MaxMessage is the size of one message, either way.
	MaxMessage = 1 << 20
	maxPosts   = 64 // waiting for the page
)

// CSP allows a page its own folder and what it makes itself. default-src 'none' covers every
// kind of request that isn't named; the sandbox takes popups, forms, downloads and navigation.
const CSP = "default-src 'none'; " +
	"script-src " + Scheme + ": blob: 'unsafe-inline' 'unsafe-eval'; " +
	"style-src " + Scheme + ": blob: data: 'unsafe-inline'; " +
	"img-src " + Scheme + ": blob: data:; " +
	"font-src " + Scheme + ": blob: data:; " +
	"media-src " + Scheme + ": blob: data:; " +
	"connect-src " + Scheme + ": blob: data:; " +
	"worker-src " + Scheme + ": blob:; " +
	"frame-src 'none'; object-src 'none'; form-action 'none'; base-uri 'none'; " +
	"sandbox allow-scripts allow-same-origin"

// Own reports an address of the page's own.
func Own(uri string) bool { return strings.HasPrefix(uri, URI) }

// isPage reports the page itself, which is the one address it can be on.
func isPage(uri string) bool { return uri == URI }

// Asset is the file inside the folder for a request's path, or "" for none. os.Root keeps it
// inside whatever this says.
func Asset(p string) string {
	p = path.Clean("/" + p)[1:]
	if p == "" || strings.ContainsRune(p, 0) {
		return ""
	}
	return p
}

// types are the files pages are made of. The system's own table differs from one computer to the
// next.
var types = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".mjs": "text/javascript; charset=utf-8", ".json": "application/json", ".txt": "text/plain; charset=utf-8",
	".csv": "text/csv; charset=utf-8", ".md": "text/plain; charset=utf-8", ".wasm": "application/wasm",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".svg": "image/svg+xml", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".wav": "audio/wav",
	".flac": "audio/flac", ".m4a": "audio/mp4", ".glb": "model/gltf-binary", ".gltf": "model/gltf+json",
}

// TypeOf is a file's kind by its name.
func TypeOf(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if t := types[ext]; t != "" {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

// What a page may send. Each message costs the UI thread a little even when it is dropped, so a
// page that doesn't stop is ended.
const (
	perSecond   = 100
	burst       = 200
	bytesSecond = 4 << 20
	bytesBurst  = 8 << 20
	floodCount  = 2000     // dropped in one second
	floodBytes  = 64 << 20 // dropped in one second
)

type verdict int

const (
	pass verdict = iota
	drop
	stop
)

// limiter is a bucket of messages and one of bytes.
type limiter struct {
	last          time.Time
	count, bytes  float64
	since         time.Time // the second drops are counted in
	lost, lostLen int
}

func newLimiter(now time.Time) *limiter {
	return &limiter{last: now, count: burst, bytes: bytesBurst, since: now}
}

func (l *limiter) take(now time.Time, size int) verdict {
	d := now.Sub(l.last).Seconds()
	l.last = now
	l.count = min(burst, l.count+d*perSecond)
	l.bytes = min(bytesBurst, l.bytes+d*bytesSecond)
	if size <= MaxMessage && l.count >= 1 && l.bytes >= float64(size) {
		l.count--
		l.bytes -= float64(size)
		return pass
	}
	if now.Sub(l.since) > time.Second {
		l.since, l.lost, l.lostLen = now, 0, 0
	}
	l.lost++
	l.lostLen += size
	if l.lost > floodCount || l.lostLen > floodBytes {
		return stop
	}
	return drop
}
