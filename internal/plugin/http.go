package plugin

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPTimeout = 30 * time.Second
	maxHTTPTimeout     = 600 * time.Second
	maxHTTPBody        = 8 << 20
	maxHTTPSave        = 512 << 20
	maxURL             = 8 << 10
	maxHeaders         = 100
	maxHeaderBytes     = 64 << 10
	maxRedirects       = 5
)

// Network replaces how plugins reach the network, for tests. The address checks always run on
// what Lookup returns, right before Dial.
type Network struct {
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	TLS    *tls.Config
}

// fetcher makes the HTTP requests of one plugin.
type fetcher struct {
	rules  []hostRule
	net    Network
	client *http.Client
}

type httpRequest struct {
	url     string
	method  string
	headers map[string]string
	body    []byte
	timeout time.Duration
	// save, when set, receives the body instead of memory.
	save func(io.Reader) error
}

type httpResponse struct {
	status  int
	headers map[string]string
	body    []byte
}

func newFetcher(rules []hostRule, n Network) *fetcher {
	if n.Lookup == nil {
		n.Lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	if n.Dial == nil {
		n.Dial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	f := &fetcher{rules: rules, net: n}
	f.client = &http.Client{
		Transport: &http.Transport{
			// No proxy: one would be told the name and connect by itself, past the address check.
			Proxy:                  nil,
			DialContext:            f.dial,
			TLSClientConfig:        n.TLS.Clone(), // the transport changes it
			ForceAttemptHTTP2:      true,
			MaxIdleConns:           4,
			IdleConnTimeout:        30 * time.Second,
			TLSHandshakeTimeout:    10 * time.Second,
			MaxResponseHeaderBytes: 256 << 10,
		},
		CheckRedirect: f.redirect,
	}
	return f
}

func (f *fetcher) close() { f.client.CloseIdleConnections() }

// check matches a URL with the permissions.
func (f *fetcher) check(u *url.URL) error {
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("the address must start with https://")
	}
	if u.User != nil {
		return errors.New("the address can't have a user name or password; send a header instead")
	}
	port := 443
	if u.Scheme == "http" {
		port = 80
	}
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	}
	for _, r := range f.rules {
		if r.allows(u.Scheme, host, port) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s://%s is not in permissions.http", errDenied, u.Scheme, cleanLine(u.Host, 100))
}

// redirect checks every hop like the first request. Headers the plugin set, which may hold a key
// for the first host, don't go to another one, and a site can't send a request to a program on
// this computer even when the plugin may reach both.
func (f *fetcher) redirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("more than %d redirects", maxRedirects)
	}
	if err := f.check(req.URL); err != nil {
		return fmt.Errorf("redirected: %w", err)
	}
	first := via[0].URL
	if req.URL.Scheme == "http" && slices.ContainsFunc(via, func(r *http.Request) bool { return r.URL.Scheme == "https" }) {
		return fmt.Errorf("%w: redirected from the internet to this computer", errDenied)
	}
	if !strings.EqualFold(first.Host, req.URL.Host) {
		for k := range req.Header {
			if k != "Accept" && k != "User-Agent" && k != "Content-Type" {
				delete(req.Header, k)
			}
		}
	}
	req.Header.Del("Referer") // it would carry the query string along
	return nil
}

// dial resolves the name itself and connects only to an address that fits it: a public name must
// have a public address (a name can be made to point at the router or a local service), and
// localhost must be this computer.
func (f *fetcher) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	local := false
	for _, r := range f.rules {
		if n, _ := strconv.Atoi(port); r.local && r.host == strings.ToLower(host) && r.port == n {
			local = true
		}
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = f.net.Lookup(ctx, host); err != nil {
		return nil, fmt.Errorf("can't find %s", host)
	}
	refused := false
	var last error
	for _, a := range addrs {
		a = a.Unmap()
		if ok := publicAddr(a); local && !a.IsLoopback() || !local && !ok {
			refused = true
			continue
		}
		c, err := f.net.Dial(ctx, network, net.JoinHostPort(a.String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	switch {
	case last != nil:
		return nil, last
	case refused:
		return nil, fmt.Errorf("%w: %s points to an address on a private network", errDenied, host)
	}
	return nil, fmt.Errorf("can't find %s", host)
}

var notPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "3fff::/20", "5f00::/16", "fec0::/10",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// publicAddr reports whether a is an ordinary internet address.
func publicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if a.Zone() != "" || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(a) {
			return false
		}
	}
	if a.Is6() {
		b := a.As16()
		// These carry an IPv4 address that a gateway would connect to.
		if netip.MustParsePrefix("64:ff9b::/96").Contains(a) {
			return publicAddr(netip.AddrFrom4([4]byte(b[12:16])))
		}
		if netip.MustParsePrefix("2002::/16").Contains(a) {
			return publicAddr(netip.AddrFrom4([4]byte(b[2:6])))
		}
	}
	return true
}

var forbiddenHeaders = map[string]bool{
	"Host": true, "Content-Length": true, "Transfer-Encoding": true, "Connection": true, "Upgrade": true,
	"Te": true, "Trailer": true, "Keep-Alive": true, "Proxy-Authorization": true, "Proxy-Connection": true,
	"Expect": true,
}

func setHeaders(h http.Header, set map[string]string) error {
	if len(set) > maxHeaders {
		return fmt.Errorf("more than %d headers", maxHeaders)
	}
	size := 0
	for k, v := range set {
		size += len(k) + len(v)
		if k == "" || strings.IndexFunc(k, func(r rune) bool { return !tokenRune(r) }) >= 0 {
			return fmt.Errorf("the header name %q isn't allowed", clip(k, 40))
		}
		// The value is never repeated: it may be a secret.
		if strings.IndexFunc(v, func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }) >= 0 {
			return fmt.Errorf("the value of the header %s has a line break or control character", k)
		}
		if forbiddenHeaders[http.CanonicalHeaderKey(k)] {
			return fmt.Errorf("the header %s can't be set", k)
		}
		h.Set(k, v)
	}
	if size > maxHeaderBytes {
		return fmt.Errorf("the headers are larger than %d KB", maxHeaderBytes>>10)
	}
	return nil
}

func tokenRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)
}

func (f *fetcher) do(ctx context.Context, r httpRequest) (*httpResponse, error) {
	if len(r.url) > maxURL {
		return nil, fmt.Errorf("the address is longer than %d KB", maxURL>>10)
	}
	u, err := url.Parse(r.url)
	if err != nil || u.Host == "" {
		return nil, errors.New("the address isn't valid") // it may have a key in it: not repeated
	}
	if err := f.check(u); err != nil {
		return nil, err
	}
	switch r.method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return nil, fmt.Errorf("the method %q isn't one of GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS", clip(r.method, 20))
	}
	rctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(rctx, r.method, u.String(), body)
	if err != nil {
		return nil, errors.New("the request isn't valid")
	}
	req.Header.Set("User-Agent", "fazai-plugin")
	if err := setHeaders(req.Header, r.headers); err != nil {
		return nil, err
	}
	// *url.Error repeats the whole address, with any key in it: only its cause is reported.
	fail := func(err error) error {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case rctx.Err() != nil:
			return fmt.Errorf("%s didn't answer within %s", u.Host, r.timeout)
		}
		return fmt.Errorf("%s: %w", u.Host, err)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fail(err)
	}
	defer resp.Body.Close()
	out := &httpResponse{status: resp.StatusCode, headers: map[string]string{}}
	for k, v := range resp.Header {
		out.headers[strings.ToLower(k)] = strings.Join(v, ", ")
	}
	limit := int64(maxHTTPBody)
	if r.save != nil {
		limit = maxHTTPSave
	}
	lr := &capReader{r: resp.Body, left: limit, max: limit}
	if r.save != nil {
		err = r.save(lr)
	} else {
		out.body, err = io.ReadAll(lr)
	}
	if err != nil {
		return nil, fail(err)
	}
	return out, nil
}

// capReader fails, rather than ending, once more than its limit was read.
type capReader struct {
	r         io.Reader
	left, max int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	if c.left -= int64(n); c.left < 0 {
		return 0, fmt.Errorf("the answer is larger than %d MB", c.max>>20)
	}
	return n, err
}
