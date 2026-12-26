package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/lua"
)

// Limits of a plugin's files. They are counted on the bytes really read, never on what a zip says.
const (
	maxZipSize   = 64 << 20
	maxFiles     = 2000
	maxFileSize  = 32 << 20
	maxTotalSize = 64 << 20
	maxCodeSize  = 1 << 20 // one .lua file
	maxNameLen   = 180
	maxDepth     = 12
	// maxRatio refuses a file that grows more than this many times when unpacked, past ratioFloor.
	maxRatio   = 200
	ratioFloor = 1 << 20
)

// bundle is a plugin's files, read once into memory: what was checked is what gets installed,
// hashed and run, whatever happens to the folder or zip meanwhile.
type bundle struct {
	manifest *Manifest
	files    map[string][]byte // slash-separated, relative
	hash     string
}

// newBundle checks files as a whole: names, manifest, and that every .lua file compiles.
func newBundle(files map[string][]byte, builtIn bool) (*bundle, error) {
	if err := checkTree(files); err != nil {
		return nil, err
	}
	raw, ok := files[manifestFile]
	if !ok {
		return nil, errors.New("there is no plugin.json")
	}
	m, err := parseManifest(raw, builtIn)
	if err != nil {
		return nil, err
	}
	if _, ok := files[m.Main]; !ok && m.Native == "" {
		return nil, fmt.Errorf("plugin.json names %q as its main file, which is missing", m.Main)
	}
	b := &bundle{manifest: m, files: files, hash: hashFiles(files)}
	if err := b.compile(); err != nil {
		return nil, err
	}
	return b, nil
}

// compile reports every .lua file that doesn't parse, so an author can fix them in one go.
func (b *bundle) compile() error {
	st := lua.New(lua.Options{MaxSteps: maxSteps, MaxMemory: maxMemory})
	var errs []error
	for _, name := range b.names() {
		if !strings.HasSuffix(name, ".lua") {
			continue
		}
		src := b.files[name]
		if len(src) > maxCodeSize {
			errs = append(errs, fmt.Errorf("%s is larger than %d KB", name, maxCodeSize>>10))
			continue
		}
		if _, err := safeLoad(st, name, src); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// safeLoad compiles, turning a crash of the parser into an error.
func safeLoad(st *lua.State, name string, src []byte) (fn *lua.Function, err error) {
	defer func() {
		if p := recover(); p != nil {
			fn, err = nil, fmt.Errorf("%s: can't be read (%v)", name, p)
		}
	}()
	return st.Load(name, string(src))
}

func (b *bundle) names() []string {
	out := make([]string, 0, len(b.files))
	for n := range b.files {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// hashFiles is a digest of every name and content; lengths keep two different trees from
// hashing the same bytes.
func hashFiles(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	field := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	for _, n := range names {
		field([]byte(n))
		field(files[n])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// checkTree checks the names of a set of files against each other and every system's rules.
func checkTree(files map[string][]byte) error {
	if len(files) > maxFiles {
		return fmt.Errorf("it has more than %d files", maxFiles)
	}
	total := 0
	seen := map[string]string{} // lower-case path → as written, for files and their folders
	isFile := map[string]bool{}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := checkFileName(n); err != nil {
			return err
		}
		if len(files[n]) > maxFileSize {
			return fmt.Errorf("%s is larger than %d MB", n, maxFileSize>>20)
		}
		if total += len(files[n]); total > maxTotalSize {
			return fmt.Errorf("its files are larger than %d MB in all", maxTotalSize>>20)
		}
		isFile[strings.ToLower(n)] = true
	}
	for _, n := range names {
		for p := n; p != "."; p = path.Dir(p) {
			key := strings.ToLower(p)
			if other, ok := seen[key]; ok && other != p {
				return fmt.Errorf("%q and %q differ only in upper case, which many systems can't keep apart", other, p)
			}
			seen[key] = p
			if p != n && isFile[key] {
				return fmt.Errorf("%q is both a file and a folder", p)
			}
		}
	}
	return nil
}

// checkFileName accepts names that mean the same relative path on Linux, macOS and Windows. Only
// ASCII: systems disagree on when two accented names are the same file.
func checkFileName(name string) error {
	bad := func(why string) error { return fmt.Errorf("the file name %q %s", clip(name, 80), why) }
	switch {
	case name == "":
		return bad("is empty")
	case len(name) > maxNameLen:
		return bad(fmt.Sprintf("is longer than %d characters", maxNameLen))
	case strings.HasPrefix(name, "/"):
		return bad("is a full path")
	}
	for i := range len(name) {
		if c := name[i]; c < 0x20 || c > 0x7e || strings.IndexByte(`\:*?"<>|`, c) >= 0 {
			return bad("has a character that isn't allowed; use letters, digits, spaces and - _ .")
		}
	}
	parts := strings.Split(name, "/")
	if len(parts) > maxDepth {
		return bad("is in too many folders")
	}
	for _, p := range parts {
		switch {
		case p == "" || p == "." || p == "..":
			return bad("leads out of the plugin or has an empty part")
		case strings.HasSuffix(p, ".") || strings.HasSuffix(p, " ") || strings.HasPrefix(p, " "):
			return bad("has a part that starts with a space, or ends with a dot or a space")
		case reservedWindowsName(p):
			return bad("is reserved on Windows")
		}
	}
	return nil
}

func reservedWindowsName(p string) bool {
	base, _, _ := strings.Cut(p, ".")
	switch base = strings.ToLower(strings.TrimRight(base, " ")); base {
	case "con", "prn", "aux", "nul", "conin$", "conout$", "clock$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) && base[3] >= '0' && base[3] <= '9'
}

// ignoredName skips what editors, version control and zip tools leave behind.
func ignoredName(name string) bool {
	for _, p := range strings.Split(name, "/") {
		switch p {
		case ".git", ".hg", ".svn", "__MACOSX", ".DS_Store", "Thumbs.db", "desktop.ini":
			return true
		}
	}
	return false
}

// readZip unpacks a zip into memory.
func readZip(data []byte) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("it isn't a zip fazai can read: %w", err)
	}
	if len(zr.File) > maxFiles {
		return nil, fmt.Errorf("it has more than %d files", maxFiles)
	}
	files := map[string][]byte{}
	var total int64
	for _, f := range zr.File {
		name := f.Name
		if !utf8.ValidString(name) {
			return nil, errors.New("it has a file name that isn't valid text")
		}
		dir := strings.HasSuffix(name, "/")
		if err := checkFileName(strings.TrimSuffix(name, "/")); err != nil && !ignoredName(name) {
			return nil, err
		}
		mode := f.Mode()
		switch {
		case mode&fs.ModeSymlink != 0:
			return nil, fmt.Errorf("%q is a link; a plugin can only have files and folders", name)
		case mode.IsDir() != dir && mode.Type() != 0, mode.Type()&^fs.ModeDir != 0:
			return nil, fmt.Errorf("%q isn't a plain file", name)
		case f.Flags&1 != 0:
			return nil, errors.New("it is protected with a password")
		}
		if dir {
			if f.UncompressedSize64 != 0 {
				return nil, fmt.Errorf("%q is a folder with contents", name)
			}
			continue
		}
		if ignoredName(name) {
			continue
		}
		if _, dup := files[name]; dup {
			return nil, fmt.Errorf("%q is in it twice", name)
		}
		body, err := readZipFile(f, maxTotalSize-total)
		if err != nil {
			return nil, err
		}
		total += int64(len(body))
		files[name] = body
	}
	return stripRoot(files)
}

func readZipFile(f *zip.File, room int64) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%q can't be unpacked: %w", f.Name, err)
	}
	defer r.Close()
	var buf bytes.Buffer
	limit := min(room, maxFileSize)
	packed := max(int64(f.CompressedSize64), 1)
	for {
		n, err := io.CopyN(&buf, r, 64<<10)
		size := int64(buf.Len())
		switch {
		case size > limit:
			return nil, fmt.Errorf("%q is too large: a file can have %d MB, and all of them %d MB", f.Name, maxFileSize>>20, maxTotalSize>>20)
		case size > ratioFloor && size/packed > maxRatio:
			return nil, fmt.Errorf("%q unpacks to far more than its size; it looks like a zip bomb", f.Name)
		case err == io.EOF:
			return buf.Bytes(), nil
		case err != nil:
			return nil, fmt.Errorf("%q can't be unpacked: %w", f.Name, err)
		case n == 0:
			return nil, fmt.Errorf("%q can't be unpacked", f.Name)
		}
	}
}

// stripRoot finds plugin.json at the root or in the one folder everything is in.
func stripRoot(files map[string][]byte) (map[string][]byte, error) {
	if _, ok := files[manifestFile]; ok || len(files) == 0 {
		return files, nil
	}
	root := ""
	for n := range files {
		dir, _, ok := strings.Cut(n, "/")
		if !ok || root != "" && dir != root {
			return nil, errors.New("there is no plugin.json at its root")
		}
		root = dir
	}
	out := make(map[string][]byte, len(files))
	for n, b := range files {
		out[strings.TrimPrefix(n, root+"/")] = b
	}
	return out, nil
}

// readFolder reads a plugin's folder. Links and special files are refused, and os.Root keeps a
// folder that changes meanwhile from leading outside.
func readFolder(dir string) (map[string][]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readFS(root.FS(), func(name string) (fs.File, error) {
		return root.OpenFile(filepath.FromSlash(name), os.O_RDONLY|openNonblock, 0)
	})
}

// readFS reads every file of fsys; open replaces fsys.Open when it isn't nil.
func readFS(fsys fs.FS, open func(string) (fs.File, error)) (map[string][]byte, error) {
	if open == nil {
		open = fsys.Open
	}
	files := map[string][]byte{}
	var total int64
	entries := 0
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if ignoredName(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entries++; entries > 2*maxFiles {
			return fmt.Errorf("it has more than %d files", maxFiles)
		}
		if err := checkFileName(name); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || isJunction(d) {
			return fmt.Errorf("%q is a link; a plugin can only have files and folders", name)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%q isn't a plain file", name)
		}
		f, err := open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%q isn't a plain file", name)
		}
		limit := min(maxTotalSize-total, maxFileSize)
		body, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil {
			return err
		}
		if int64(len(body)) > limit {
			return fmt.Errorf("%q is too large: a file can have %d MB, and all of them %d MB", name, maxFileSize>>20, maxTotalSize>>20)
		}
		total += int64(len(body))
		files[name] = body
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// readSource reads a plugin from a folder or a .zip.
func readSource(p string) (*bundle, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, fmt.Errorf("can't open the plugin: %w", err)
	}
	var files map[string][]byte
	switch {
	case info.IsDir():
		files, err = readFolder(p)
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is neither a folder nor a zip", p)
	default:
		var data []byte
		if data, err = readLimited(p, maxZipSize); err == nil {
			files, err = readZip(data)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
	}
	return newBundle(files, false)
}

func readLimited(p string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("it isn't a plain file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("it is larger than %d MB", limit>>20)
	}
	return data, err
}

// writeZip packs files for sharing, in a stable order.
func writeZip(w io.Writer, files map[string][]byte) error {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	zw := zip.NewWriter(w)
	for _, n := range names {
		f, err := zw.Create(n)
		if err != nil {
			return err
		}
		if _, err := f.Write(files[n]); err != nil {
			return err
		}
	}
	return zw.Close()
}
