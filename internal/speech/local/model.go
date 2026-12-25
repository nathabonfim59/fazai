package local

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// What the settings page and `fazai voice` say about the model.
const (
	ModelName   = "Phonon 31M"
	ModelSource = "huggingface.co"
)

// The model is pinned: a new revision can sound different or need another ptts, so it comes with
// a fazai release that was tested with it.
const (
	modelRepo     = "gradium/phonon-31m-en"
	modelRevision = "a924866d9e6e2ad91fc3c797d3ef28587f021026"
	modelLicence  = "Apache 2.0"
	modelBase     = "https://huggingface.co/" + modelRepo + "/resolve/" + modelRevision + "/"
	// The folder carries the revision, so another one never mixes with it.
	modelFolder = "phonon-31m-en-a924866d"
)

type modelFile struct {
	name   string
	size   int64
	sha256 string
}

// Every file the helper reads. The large two match the SHA-256 Hugging Face publishes for them;
// for the other two it publishes only Git's SHA-1, which matches too.
var modelFiles = []modelFile{
	{"config.json", 4634, "b5d0f88353638370d94035b7d73d7d6577c0554d78f8d7ecfd40490aae39ae85"},
	{"tokenizer.json", 277967, "691a00068fa7b989f2f3e5ae5daa2d1a5bb319f2d5360deafcfb19a8bb6e7936"},
	{"default-voice.safetensors", 256136, "dc537478eaadc1a5257fcda2e3501ab81e14c111a5d95a5838f350db2afd0f1a"},
	{"model.q8.gguf", 64512352, "a7d9aad2cd6dc66473f24a08bc6d2939030ef4d751ef82349361fbef3272dbae"},
}

// ErrNotDownloaded says that the model isn't on this computer, or not all of it.
var ErrNotDownloaded = errors.New("the voice model isn't downloaded")

const (
	tempPrefix = ".download-"
	// A temporary file this old belongs to a download that crashed. A live one is written to all
	// the time, also when another fazai does it.
	staleTemp = time.Hour
	// A connection that brings nothing for this long is given up.
	stallLimit = time.Minute
)

// Model is the voice model's folder. Nothing is ever fetched except by Download.
type Model struct {
	dir       string
	base      string
	files     []modelFile
	transport http.RoundTripper
	stall     time.Duration
}

// NewModel names the model in the voices folder dir; "" is DefaultDir. Nothing is created.
func NewModel(dir string) (*Model, error) {
	if dir == "" {
		var err error
		if dir, err = DefaultDir(); err != nil {
			return nil, err
		}
	}
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("the voices folder %q isn't a full path", dir)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	// The files are compared byte for byte, and their size with what the server announces.
	t.DisableCompression = true
	return &Model{dir: filepath.Join(dir, modelFolder), base: modelBase, files: modelFiles, transport: t, stall: stallLimit}, nil
}

// DefaultDir is where voices are kept: a data folder and not the state folder, since they can be
// downloaded again and needn't be backed up.
func DefaultDir() (string, error) {
	if base := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(base) {
		return filepath.Join(base, "fazai", "voices"), nil
	}
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(base) {
			return filepath.Join(base, "fazai", "voices"), nil
		}
		return "", errors.New("can't find the folder for voices: LOCALAPPDATA isn't set")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("can't find the folder for voices: %w", err)
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "fazai", "voices"), nil
	}
	return filepath.Join(home, ".local", "share", "fazai", "voices"), nil
}

// Path is the model's own folder.
func (m *Model) Path() string { return m.dir }

// Licence is the licence of the model's files, for people.
func (m *Model) Licence() string { return modelLicence }

// Size is how many bytes Download fetches in all.
func (m *Model) Size() int64 {
	var n int64
	for _, f := range m.files {
		n += f.size
	}
	return n
}

// Status is nil when the model is complete, else an error that wraps ErrNotDownloaded. It looks
// only at names and sizes: the content was checked when it was downloaded.
func (m *Model) Status() error {
	missing := 0
	for _, f := range m.files {
		info, err := os.Stat(filepath.Join(m.dir, f.name))
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.size {
			missing++
		}
	}
	switch missing {
	case 0:
		return nil
	case len(m.files):
		return ErrNotDownloaded
	}
	return fmt.Errorf("%w completely: download it again", ErrNotDownloaded)
}

// Download fetches what is missing or damaged, and returns once the model is complete and
// checked. progress, which may be nil, is told the bytes so far and in all, from the calling
// goroutine. When ctx ends, the file on its way is thrown away and complete ones are kept.
func (m *Model) Download(ctx context.Context, progress func(done, total int64)) error {
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return fmt.Errorf("can't create the voices folder: %w", err)
	}
	m.removeTemps(staleTemp)
	var done int64
	total := m.Size()
	progress(0, total)
	for _, f := range m.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !m.intact(f) {
			if err := m.fetch(ctx, f, func(n int64) { progress(done+n, total) }); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("couldn't download the voice model: %w", err)
			}
		}
		done += f.size
		progress(done, total)
	}
	return nil
}

// Remove deletes the model and nothing else that may be in its folder. A missing model is fine.
func (m *Model) Remove() error {
	var errs []error
	for _, f := range m.files {
		if err := os.Remove(filepath.Join(m.dir, f.name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	m.removeTemps(0)
	if len(errs) > 0 {
		return fmt.Errorf("couldn't remove the voice model: %w", errors.Join(errs...))
	}
	// Fails when something else is in there, which then stays.
	_ = os.Remove(m.dir)
	return nil
}

func (m *Model) removeTemps(older time.Duration) {
	entries, _ := os.ReadDir(m.dir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), tempPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) >= older {
			_ = os.Remove(filepath.Join(m.dir, e.Name()))
		}
	}
}

func (m *Model) intact(f modelFile) bool {
	file, err := os.Open(filepath.Join(m.dir, f.name))
	if err != nil {
		return false
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() != f.size {
		return false
	}
	sum := sha256.New()
	_, err = io.Copy(sum, file)
	return err == nil && hex.EncodeToString(sum.Sum(nil)) == f.sha256
}

// fetch puts one file in place. Nothing shows up under the file's name before it was checked.
func (m *Model) fetch(ctx context.Context, f modelFile, progress func(int64)) (err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+f.name, nil)
	if err != nil {
		return err
	}
	if err := checkURL(req.URL); err != nil {
		return err
	}
	req.Header.Set("User-Agent", "fazai")
	client := &http.Client{Transport: m.transport, CheckRedirect: checkRedirect}
	resp, err := client.Do(req)
	if err != nil {
		// Without the address: a redirect's one is long and signed.
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", ModelSource, resp.Status)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != f.size {
		return fmt.Errorf("%s has %d bytes instead of %d", f.name, resp.ContentLength, f.size)
	}

	tmp, err := os.CreateTemp(m.dir, tempPrefix+"*")
	if err != nil {
		return err
	}
	defer func() {
		_ = tmp.Close()
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	stalled := time.AfterFunc(m.stall, func() { cancel(fmt.Errorf("%s stopped sending", ModelSource)) })
	defer stalled.Stop()
	sum := sha256.New()
	body := &meter{r: resp.Body, seen: func(n int64) { stalled.Reset(m.stall); progress(n) }}
	// One byte more than expected is enough to know that it is too large.
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(body, f.size+1))
	switch {
	case context.Cause(ctx) != nil:
		return context.Cause(ctx)
	case err != nil:
		return fmt.Errorf("%s: %w", f.name, err)
	case n > f.size:
		return fmt.Errorf("%s is larger than it should be", f.name)
	case n < f.size:
		return fmt.Errorf("%s: the connection ended early", f.name)
	case hex.EncodeToString(sum.Sum(nil)) != f.sha256:
		return fmt.Errorf("%s isn't the file fazai expects: its checksum is wrong", f.name)
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(m.dir, f.name))
}

// meter reports how much was read, at most ten times a second.
type meter struct {
	r    io.Reader
	n    int64
	last time.Time
	seen func(int64)
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	m.n += int64(n)
	if n > 0 && time.Since(m.last) >= 100*time.Millisecond {
		m.last = time.Now()
		m.seen(m.n)
	}
	return n, err
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	return checkURL(req.URL)
}

// checkURL accepts https on Hugging Face's own hosts. The files come from its delivery hosts
// under hf.co, whose names change with the region.
func checkURL(u *url.URL) error {
	host := strings.ToLower(u.Hostname())
	own := false
	for _, h := range []string{"huggingface.co", "hf.co"} {
		own = own || host == h || strings.HasSuffix(host, "."+h)
	}
	if u.Scheme != "https" || !own || (u.Port() != "" && u.Port() != "443") || u.User != nil {
		return fmt.Errorf("refused to follow the download to %s://%s", u.Scheme, u.Host)
	}
	return nil
}
