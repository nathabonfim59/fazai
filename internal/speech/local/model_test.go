package local

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// server is Hugging Face for a test: every host name leads to it, over https.
type server struct {
	*Model
	t     *testing.T
	data  map[string][]byte
	hits  atomic.Int32
	hosts chan string
}

func newServer(t *testing.T, h func(w http.ResponseWriter, r *http.Request, data []byte)) *server {
	t.Helper()
	m, err := NewModel(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &server{Model: m, t: t, data: map[string][]byte{}, hosts: make(chan string, 100)}
	m.files = nil
	for name, size := range map[string]int{"small.json": 10, "large.gguf": 3 << 20} {
		data := bytes.Repeat([]byte(name), size/len(name)+1)[:size]
		sum := sha256.Sum256(data)
		s.data[name] = data
		m.files = append(m.files, modelFile{name, int64(size), hex.EncodeToString(sum[:])})
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		s.hosts <- r.Host
		h(w, r, s.data[filepath.Base(r.URL.Path)])
	}))
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	m.transport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "example.com"}, // the test certificate's name
	}
	return s
}

func send(w http.ResponseWriter, _ *http.Request, data []byte) { _, _ = w.Write(data) }

// left lists what a download left in the folder.
func (s *server) left() []string {
	s.t.Helper()
	entries, err := os.ReadDir(s.Path())
	if err != nil && !os.IsNotExist(err) {
		s.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestDownload(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, data []byte) {
		if r.Host == "huggingface.co" {
			http.Redirect(w, r, "https://us.aws.cdn.hf.co/x/"+filepath.Base(r.URL.Path), http.StatusFound)
			return
		}
		send(w, r, data)
	})
	if err := s.Status(); !errors.Is(err, ErrNotDownloaded) {
		t.Fatalf("before: %v", err)
	}
	var last, calls int64
	err := s.Download(t.Context(), func(done, total int64) {
		if done < last || total != s.Size() {
			t.Errorf("progress went from %d to %d of %d", last, done, total)
		}
		last = done
		calls++
	})
	if err != nil {
		t.Fatal(err)
	}
	if last != s.Size() || calls < 3 {
		t.Errorf("progress ended at %d of %d after %d calls", last, s.Size(), calls)
	}
	if err := s.Status(); err != nil {
		t.Errorf("after: %v", err)
	}
	if left := s.left(); len(left) != 2 {
		t.Errorf("the folder has %v", left)
	}

	// Again: nothing to fetch. After damage: only that file.
	before := s.hits.Load()
	if err := s.Download(t.Context(), nil); err != nil || s.hits.Load() != before {
		t.Errorf("a complete model was fetched again (%v)", err)
	}
	damaged := bytes.Clone(s.data["large.gguf"])
	damaged[1000] ^= 1
	if err := os.WriteFile(filepath.Join(s.Path(), "large.gguf"), damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Download(t.Context(), nil); err != nil || s.hits.Load() != before+2 {
		t.Errorf("repair took %d requests (%v)", s.hits.Load()-before, err)
	}
	if got, _ := os.ReadFile(filepath.Join(s.Path(), "large.gguf")); !bytes.Equal(got, s.data["large.gguf"]) {
		t.Error("the damaged file is still there")
	}
}

func TestDownloadRefuses(t *testing.T) {
	redirect := func(to string) func(http.ResponseWriter, *http.Request, []byte) {
		return func(w http.ResponseWriter, r *http.Request, data []byte) {
			if r.Host != "huggingface.co" || strings.HasPrefix(r.URL.Path, "/again") {
				send(w, r, data) // would succeed if it were followed
				return
			}
			http.Redirect(w, r, to+filepath.Base(r.URL.Path), http.StatusFound)
		}
	}
	for name, c := range map[string]struct {
		h    func(http.ResponseWriter, *http.Request, []byte)
		want string
	}{
		"wrong checksum": {func(w http.ResponseWriter, r *http.Request, data []byte) {
			data = bytes.Clone(data)
			data[len(data)-1] ^= 1
			send(w, r, data)
		}, "checksum is wrong"},
		"too large, announced": {func(w http.ResponseWriter, r *http.Request, data []byte) {
			w.Header().Set("Content-Length", "99999999999")
			send(w, r, data)
		}, "bytes instead of"},
		"too large, endless": {func(w http.ResponseWriter, r *http.Request, data []byte) {
			for r.Context().Err() == nil {
				if _, err := w.Write(make([]byte, 1<<16)); err != nil {
					return
				}
			}
		}, "larger than it should be"},
		"too short": {func(w http.ResponseWriter, r *http.Request, data []byte) {
			_, _ = w.Write(data[:len(data)/2])
			w.(http.Flusher).Flush() // no Content-Length
		}, "ended early"},
		"connection cut": {func(w http.ResponseWriter, r *http.Request, data []byte) {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:len(data)/2])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, "EOF"},
		"not found": {func(w http.ResponseWriter, r *http.Request, _ []byte) {
			http.NotFound(w, r)
		}, "answered 404"},
		"redirect to another host": {redirect("https://huggingface.co.evil.example/"), "refused to follow"},
		"redirect to a lookalike":  {redirect("https://evilhf.co/"), "refused to follow"},
		"redirect to http":         {redirect("http://cdn.hf.co/"), "refused to follow"},
		"redirect to another port": {redirect("https://cdn.hf.co:8443/"), "refused to follow"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServer(t, c.h)
			err := s.Download(t.Context(), nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			if left := s.left(); len(left) != 0 {
				t.Errorf("left %v behind", left)
			}
			if err := s.Status(); !errors.Is(err, ErrNotDownloaded) {
				t.Errorf("status %v", err)
			}
		})
	}
}

func TestDownloadCancelAndStall(t *testing.T) {
	half := func(w http.ResponseWriter, r *http.Request, data []byte) {
		_, _ = w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	s := newServer(t, half)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-s.hosts
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if err := s.Download(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if left := s.left(); len(left) != 0 {
		t.Errorf("left %v behind", left)
	}

	s = newServer(t, half)
	s.stall = 100 * time.Millisecond
	if err := s.Download(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "stopped sending") {
		t.Errorf("stalled: %v", err)
	}
}

func TestRemoveKeepsOtherFiles(t *testing.T) {
	s := newServer(t, send)
	if err := s.Remove(); err != nil {
		t.Errorf("nothing to remove: %v", err)
	}
	if err := s.Download(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes.txt", tempPrefix + "old"} {
		if err := os.WriteFile(filepath.Join(s.Path(), name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remove(); err != nil {
		t.Fatal(err)
	}
	if left := s.left(); len(left) != 1 || left[0] != "notes.txt" {
		t.Errorf("left %v", left)
	}
	if err := s.Status(); !errors.Is(err, ErrNotDownloaded) {
		t.Errorf("status %v", err)
	}
}

// The addresses really used, and a manifest that is complete.
func TestManifest(t *testing.T) {
	m, err := NewModel(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.files) != 4 || m.Size() != 65051089 {
		t.Errorf("%d files, %d bytes", len(m.files), m.Size())
	}
	for _, f := range m.files {
		if sum, err := hex.DecodeString(f.sha256); err != nil || len(sum) != sha256.Size || f.size <= 0 {
			t.Errorf("%+v", f)
		}
		u, err := url.Parse(m.base + f.name)
		if err != nil || checkURL(u) != nil || !strings.Contains(u.Path, modelRevision) {
			t.Errorf("address %v", u)
		}
	}
	if _, err := NewModel("relative"); err == nil {
		t.Error("took a relative folder")
	}
}

func TestDefaultDir(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	if dir, err := DefaultDir(); err != nil || dir != filepath.Join(data, "fazai", "voices") {
		t.Errorf("%q, %v", dir, err)
	}
}
