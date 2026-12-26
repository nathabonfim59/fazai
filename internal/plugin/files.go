package plugin

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/nathabonfim59/fazai/internal/winsys"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
)

const (
	maxReadFile = 8 << 20
	maxListed   = 10_000
)

// fileAccess is one plugin's reach on the disk. Every path is resolved against the folder that
// grants it and opened through os.Root, so a link or a folder swapped at the last moment can't
// lead out of it.
type fileAccess struct {
	home      string
	dataDir   string // always allowed
	pluginDir string // readable: the plugin's own files
	now       atomic.Pointer[access]
	private   []string // see checkUserFolder
	protected []string // fazai's own folders: no permission reaches them
	programs  []string // folders programs are started from: never written to
	links     func() []string
	made      func(g *grant, id string) error // a folder that wasn't there was made
	only      string                          // in a test: nothing outside this folder is reached
	denied    bool                            // something was refused by permission (see dryLoad)
}

// newFileAccess reaches the plugin's own folders only, until now is set.
func newFileAccess(home, dataDir, pluginDir string, protected []string) *fileAccess {
	a := &fileAccess{home: home, dataDir: dataDir, pluginDir: pluginDir}
	a.now.Store(&access{})
	for _, d := range protected {
		if d != "" {
			a.protected = append(a.protected, realPath(d))
		}
	}
	return a
}

// expand turns a path as a plugin writes it into a clean one: ~/ is the home folder, and what
// isn't absolute is in the plugin's data folder.
func (a *fileAccess) expand(p string) string {
	if p == "~" {
		return a.home
	}
	if full, ok := expandHome(a.home, p); ok {
		return full
	}
	return filepath.Join(a.dataDir, filepath.FromSlash(p))
}

// realPath resolves the links of as much of p as exists.
func realPath(p string) string {
	rest := ""
	for dir := filepath.Clean(p); ; {
		if r, err := winsys.Resolve(dir); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Clean(p)
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// chain is a folder and those around it that exist, for telling places by what they are.
type chain struct {
	path string
	on   []spotOnDisk
}

type spotOnDisk struct {
	path string
	info os.FileInfo
}

func chainOf(p string) chain {
	c := chain{path: p}
	for {
		if info, err := os.Stat(p); err == nil {
			c.on = append(c.on, spotOnDisk{p, info})
		}
		up := filepath.Dir(p)
		if up == p {
			return c
		}
		p = up
	}
}

// from gives the way from place down to the folder, when it is place or in it.
func (c chain) from(place string) (string, bool) {
	info, err := os.Stat(place)
	if err != nil {
		return "", false
	}
	for _, d := range c.on {
		if os.SameFile(d.info, info) {
			rel, err := filepath.Rel(d.path, c.path)
			return rel, err == nil
		}
	}
	return "", false
}

// holds reports whether place is the folder, or in it.
func (c chain) holds(place string) bool {
	info, err := os.Stat(c.path)
	return place != "" && err == nil &&
		slices.ContainsFunc(chainOf(realPath(place)).on, func(d spotOnDisk) bool { return os.SameFile(d.info, info) })
}

func (c chain) touches(place string) bool {
	_, in := c.from(place)
	return in || c.holds(place)
}

// errDenied marks a refusal by permission, as opposed to a file that isn't there.
var errDenied = errors.New("not allowed")

// spot is a path the plugin may use: the real folder it is opened through, and the path inside it,
// "." for the folder itself.
type spot struct {
	dir, rel, full string
	g              *grant
	from           *access // that allowed it
}

// find looks for the grant that covers path, the closest one first.
func (a *fileAccess) find(path string, write bool) (s spot, err error) {
	defer func() { a.denied = a.denied || errors.Is(err, errDenied) }()
	if path == "" || strings.ContainsRune(path, 0) {
		return s, errors.New("the path is empty or has a NUL character")
	}
	if err := checkName(path); err != nil {
		return s, err
	}
	full, now := a.expand(path), a.now.Load()
	grants := []*grant{{path: a.dataDir, own: true, write: true}}
	if a.pluginDir != "" {
		grants = append(grants, &grant{path: a.pluginDir, own: true})
	}
	for i := range now.grants {
		grants = append(grants, &now.grants[i])
	}
	grants = slices.DeleteFunc(grants, func(g *grant) bool {
		return write && !g.write || !inside(g.path, full) || g.file && !samePath(g.path, full)
	})
	slices.SortStableFunc(grants, func(x, y *grant) int { return len(y.path) - len(x.path) })
	for _, g := range grants {
		s, gerr := a.try(now, g, path, full, write)
		if gerr == nil {
			return s, nil
		}
		if err == nil {
			err = gerr
		}
	}
	if err == nil {
		what := "read"
		if write {
			what = "write"
		}
		err = fmt.Errorf("%w: %s is not in a folder listed in permissions.%s, nor one the user allowed", errDenied, path, what)
	}
	return spot{}, err
}

// try checks what g allows against the disk as it is now.
func (a *fileAccess) try(now *access, g *grant, path, full string, write bool) (spot, error) {
	s := spot{dir: g.path, full: full, g: g, from: now}
	off := func(o string) error {
		return fmt.Errorf("%w: the user switched off %s for this plugin", errDenied, tilde(a.home, o))
	}
	if !g.own {
		if o := now.blocked(g, full); o != "" {
			return s, off(o)
		}
		s.dir = realPath(g.path)
		if err := g.moved(); err != nil { // it has to be the same place still
			return s, fmt.Errorf("%w: %s %w", errDenied, g.path, err)
		}
		if g.user {
			if _, err := checkUserPath(a.home, a.private, g.path, g.file); err != nil {
				return s, err
			}
		} else if why := keyLimits(a.home, a.private, g.path, s.dir, false); why != "" {
			return s, fmt.Errorf("%w: %s %s", errDenied, g.path, why)
		}
		if err := a.checkGrant(g.path, s.dir); err != nil {
			return s, err
		}
	}
	rel, ok := below(runtime.GOOS, g.path, full, false)
	if g.file {
		// A link here would lead to another file next to it.
		if info, err := os.Lstat(s.dir); err == nil && !info.Mode().IsRegular() {
			return s, fmt.Errorf("%w: %s isn't a file any more", errDenied, path)
		}
		s.dir, s.rel = filepath.Split(s.dir)
		s.dir = filepath.Clean(s.dir)
	} else if s.rel = filepath.Join(rel...); s.rel == "" {
		s.rel = "."
	}
	if !ok || !filepath.IsLocal(s.rel) {
		return s, fmt.Errorf("%w: %s", errDenied, path)
	}
	target := filepath.Join(s.dir, s.rel)
	if o := now.offAt(g, realPath(target), s.dir); o != "" {
		return s, off(o)
	}
	if write {
		if err := a.checkTarget(target); err != nil {
			return s, err
		}
	}
	return s, nil
}

// still checks that a file being written may still be: the user can take a folder back while a
// download runs.
func (a *fileAccess) still(s spot, path string) error {
	if a.now.Load() == s.from {
		return nil
	}
	now, err := a.find(path, true)
	if err == nil && now.dir != s.dir {
		err = fmt.Errorf("%w: %s leads somewhere else now", errDenied, path)
	}
	return err
}

// checkOpened refuses to open a file of a switched-off folder in its app for the plugin. Nothing
// else is checked: the user is told about the file, and the plugin doesn't get what is in it.
func (a *fileAccess) checkOpened(args []byte) error {
	var p struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(args, &p) != nil || p.Path == "" {
		return nil // the tool says so
	}
	full, now := a.expand(p.Path), a.now.Load()
	real := realPath(full)
	for i := range now.grants {
		if g := &now.grants[i]; g.user && inside(g.path, full) && now.blocked(g, full) == "" && now.offAt(g, real, realPath(g.path)) == "" {
			return nil
		}
	}
	g := &grant{path: full}
	o := now.blocked(g, full)
	if o == "" {
		o = now.offAt(g, real, "")
	}
	if o != "" {
		return fmt.Errorf("%w: the user switched off %s for this plugin", errDenied, tilde(a.home, o))
	}
	return nil
}

// whileAllowed stops a long write when the folder is taken away.
type whileAllowed struct {
	io.Writer
	check func() error
}

func (w whileAllowed) Write(p []byte) (int, error) {
	if err := w.check(); err != nil {
		return 0, err
	}
	return w.Writer.Write(p)
}

// checkTarget keeps a plugin from writing what would then run with more rights than its own: a
// program in a folder of PATH, or the code of a plugin that is used in place. target is below a
// real folder.
func (a *fileAccess) checkTarget(target string) error {
	if a.dataDir != "" && inside(a.dataDir, target) {
		return nil
	}
	at := realPath(target)
	real, chain := strings.ToLower(at), chainOf(at) // some disks ignore upper case
	within := func(dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool {
			_, in := chain.from(d)
			return in || inside(strings.ToLower(realPath(d)), real)
		})
	}
	switch {
	case within(a.programs):
		return fmt.Errorf("%w: programs are started from the folder of %s", errDenied, target)
	case startsItself(a.home, a.private, at):
		return fmt.Errorf("%w: %s would run or be read by itself, without you starting it", errDenied, target)
	case a.links != nil && within(a.links()):
		return fmt.Errorf("%w: %s belongs to the code of a plugin", errDenied, target)
	}
	return nil
}

// open is find, with the folder opened. The caller closes the root.
func (a *fileAccess) open(path string, write bool) (root *os.Root, s spot, err error) {
	s, err = a.find(path, write)
	if err != nil {
		return nil, s, err
	}
	if write {
		perm := fs.FileMode(0o755)
		if s.dir == a.dataDir {
			perm = 0o700
		}
		if err := a.makeFolder(&s, perm); err != nil {
			return nil, s, plainPathError(path, err)
		}
	}
	root, err = os.OpenRoot(s.dir)
	if err != nil {
		return nil, s, plainPathError(path, err)
	}
	if !s.g.own {
		if err := checkRoot(root, s.dir, s.g.id); err != nil {
			root.Close()
			return nil, s, fmt.Errorf("%w: %s %w", errDenied, path, err)
		}
	}
	return root, s, nil
}

// makeFolder makes the folder of s when it isn't there. One the user agreed to before there was any
// is from then on the one that was made.
func (a *fileAccess) makeFolder(s *spot, perm fs.FileMode) error {
	if s.g.own || s.g.user || s.g.file {
		return os.MkdirAll(s.dir, perm)
	}
	if err := os.MkdirAll(filepath.Dir(s.dir), perm); err != nil {
		return err
	}
	if err := os.Mkdir(s.dir, perm); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil // checkRoot looks whether it is the right one
		}
		return err
	}
	g := *s.g
	if g.id = placeID(s.dir, false); g.id == s.g.id {
		return nil
	}
	if a.made != nil {
		if err := a.made(s.g, g.id); err != nil {
			return err
		}
		s.from = a.now.Load()
	}
	s.g = &g
	return nil
}

// checkRoot makes sure that the folder that was opened is the one that was checked: a link can take
// its place in between. id is what the user agreed to, if that is known.
func checkRoot(root *os.Root, dir, id string) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	if id != "" {
		if is, err := winsys.OpenedID(d); err != nil || is != id {
			return errElsewhere
		}
	}
	if at, err := winsys.OpenedPath(d); err == nil {
		if samePath(at, dir) {
			return nil
		}
		if runtime.GOOS != "darwin" {
			return errElsewhere
		}
	}
	// A Mac's disk ignores how an accent is written too, and tells the name as it was first written.
	// Without /proc there is only this either.
	is, err := d.Stat()
	if err != nil {
		return err
	}
	if was, err := os.Lstat(dir); err != nil || !os.SameFile(is, was) {
		return errElsewhere
	}
	return nil
}

var errElsewhere = errors.New("leads somewhere else now")

// checkOpen is the same for a file or folder in root: it is in there, and in no switched-off folder.
func (a *fileAccess) checkOpen(root *os.Root, s spot, f *os.File, path string) error {
	if s.g.own {
		return nil
	}
	if s.g.file {
		// The name must be that very file, and not a link to another one.
		is, err := f.Stat()
		if err != nil {
			return err
		}
		if at, err := root.Lstat(s.rel); err != nil || !at.Mode().IsRegular() || !os.SameFile(at, is) {
			return fmt.Errorf("%w: %s isn't the file you allowed any more", errDenied, path)
		}
	}
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	dir, err := winsys.OpenedPath(d)
	at, err2 := winsys.OpenedPath(f)
	if err != nil || err2 != nil {
		return nil // no way to tell here; os.Root didn't leave the folder
	}
	if !inside(dir, at) {
		return fmt.Errorf("%w: %s leads out of the allowed folder", errDenied, path)
	}
	if s.from.offAt(s.g, at, dir) != "" {
		a.denied = true
		return fmt.Errorf("%w: %s leads into a folder the user switched off", errDenied, path)
	}
	return nil
}

// checkGrant refuses a folder whose real place holds, or is in, fazai's own folders or the whole
// home folder: a plugin that could write there could give itself any permission.
func (a *fileAccess) checkGrant(grant, dir string) error {
	if a.only != "" && !inside(realPath(a.only), dir) {
		return fmt.Errorf("%w: a test reaches no files outside its own home folder, and %s is", errDenied, grant)
	}
	chain := chainOf(dir)
	if inside(dir, realPath(a.home)) || chain.holds(a.home) {
		return fmt.Errorf("%w: %s holds the whole home folder", errDenied, grant)
	}
	if err := checkName(dir); err != nil {
		return err
	}
	if why := ownShare(dir); why != "" {
		return fmt.Errorf("%w: %s %s", errDenied, grant, why)
	}
	for _, p := range a.protected {
		if inside(dir, p) || inside(p, dir) || chain.touches(p) {
			return fmt.Errorf("%w: %s holds fazai's own files", errDenied, grant)
		}
	}
	return nil
}

// plainPathError keeps the reason and the path as the plugin wrote it.
func plainPathError(path string, err error) error {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		err = pe.Err
	case errors.As(err, &le):
		err = le.Err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s doesn't exist%w", path, hidden{err})
	case strings.Contains(err.Error(), "path escapes"):
		return fmt.Errorf("%w: %s leads out of the allowed folder", errDenied, path)
	}
	return fmt.Errorf("%s: %w", path, err)
}

// hidden keeps an error for errors.Is without repeating it in the text.
type hidden struct{ err error }

func (hidden) Error() string   { return "" }
func (h hidden) Unwrap() error { return h.err }

// openFile opens a regular file for reading.
func (a *fileAccess) openFile(path string) (f *os.File, real string, err error) {
	root, s, err := a.open(path, false)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	f, err = root.OpenFile(s.rel, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, "", plainPathError(path, err)
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("it isn't a file")
	}
	if err == nil {
		err = a.checkOpen(root, s, f, path)
	}
	if err != nil {
		f.Close()
		return nil, "", plainPathError(path, err)
	}
	return f, filepath.Join(root.Name(), s.rel), nil
}

func (a *fileAccess) readFile(path string, limit int64) ([]byte, error) {
	f, _, err := a.openFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, plainPathError(path, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d MB", path, limit>>20)
	}
	return data, nil
}

// writeFile replaces a file with what fill writes, through a temporary file next to it, so a
// failure never leaves half a file. The file's permissions are kept. It returns the full path.
func (a *fileAccess) writeFile(path string, fill func(io.Writer) error) (string, error) {
	root, s, err := a.open(path, true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	rel := s.rel
	if rel == "." {
		return "", fmt.Errorf("%s is a folder", path)
	}
	perm := fs.FileMode(0o644)
	if inside(a.dataDir, a.expand(path)) {
		perm = 0o600
	}
	// A link inside the folder is followed there: the file it names is the one replaced.
	for hops := 0; ; hops++ {
		info, err := root.Lstat(rel)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "", plainPathError(path, err)
		}
		if info.Mode().IsRegular() {
			perm = info.Mode().Perm()
			break
		}
		if info.Mode()&fs.ModeSymlink == 0 || hops == 8 || s.g.file {
			return "", fmt.Errorf("%s isn't a file", path)
		}
		target, err := root.Readlink(rel)
		if err != nil {
			return "", plainPathError(path, err)
		}
		if rel = filepath.Join(filepath.Dir(rel), target); filepath.IsAbs(target) || !filepath.IsLocal(rel) {
			a.denied = true
			return "", fmt.Errorf("%w: %s leads out of the allowed folder", errDenied, path)
		}
		real := filepath.Join(root.Name(), rel)
		if err := a.checkTarget(real); err != nil {
			return "", err
		}
		// find can't follow a link to a file that isn't there yet.
		if s.from.offAt(s.g, realPath(real), s.dir) != "" {
			a.denied = true
			return "", fmt.Errorf("%w: %s leads into a folder the user switched off", errDenied, path)
		}
	}
	dir := filepath.Dir(rel)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return "", plainPathError(path, err)
	}
	// From here on only this folder is used, by its handle: no name on the way to it counts any more.
	in, err := a.openParent(root, s, rel, path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	name, tmp := filepath.Base(rel), ".fazai-"+rand.Text()+".tmp"
	f, err := in.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", plainPathError(path, err)
	}
	allowed := func() error { return a.still(s, path) }
	if err = fill(whileAllowed{f, allowed}); err == nil {
		err = f.Chmod(perm)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = allowed()
	}
	if err == nil {
		err = in.Rename(tmp, name)
	}
	if err != nil {
		_ = in.Remove(tmp)
		return "", plainPathError(path, err)
	}
	return filepath.Join(root.Name(), rel), nil
}

func (a *fileAccess) stat(path string) (listedFile, error) {
	root, s, err := a.open(path, false)
	if err != nil {
		return listedFile{}, err
	}
	defer root.Close()
	look := root.Stat
	if s.g.file {
		look = root.Lstat // a link would tell of another file
	}
	info, err := look(s.rel)
	if err != nil {
		return listedFile{}, plainPathError(path, err)
	}
	return listedFile{name: filepath.Base(a.expand(path)), dir: info.IsDir(), size: info.Size(), modified: info.ModTime().Unix()}, nil
}

type listedFile struct {
	name     string
	dir      bool
	size     int64
	modified int64
}

func (a *fileAccess) list(path string) ([]listedFile, error) {
	root, s, err := a.open(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	d, err := root.OpenFile(s.rel, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, plainPathError(path, err)
	}
	defer d.Close()
	if err := a.checkOpen(root, s, d, path); err != nil {
		return nil, err
	}
	names, err := d.Readdirnames(maxListed + 1)
	if err != nil && err != io.EOF {
		return nil, plainPathError(path, err)
	}
	if len(names) > maxListed {
		return nil, fmt.Errorf("%s has more than %d files", path, maxListed)
	}
	slices.Sort(names)
	out := make([]listedFile, 0, len(names))
	for _, n := range names {
		// Through the root: a link that leads out isn't followed, and is left out.
		in := filepath.Join(s.rel, n)
		info, err := root.Stat(in)
		if err != nil {
			continue
		}
		if len(s.from.off) > 0 && !s.g.own {
			// What is switched off is left out too, and a link to it.
			at := filepath.Join(s.dir, in)
			link, err := root.Lstat(in)
			if err != nil || s.from.blocked(s.g, filepath.Join(s.full, n)) != "" ||
				(info.IsDir() || link.Mode()&fs.ModeSymlink != 0) && s.from.offAt(s.g, realPath(at), s.dir) != "" {
				continue
			}
		}
		out = append(out, listedFile{name: n, dir: info.IsDir(), size: info.Size(), modified: info.ModTime().Unix()})
	}
	return out, nil
}

func (a *fileAccess) exists(path string) (bool, error) {
	root, s, err := a.open(path, false)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer root.Close()
	switch _, err := root.Stat(s.rel); {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return false, nil
	default:
		return false, plainPathError(path, err)
	}
}

func (a *fileAccess) remove(path string) error {
	root, s, err := a.open(path, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if s.rel == "." {
		return fmt.Errorf("%w: %s is the folder the permission is for", errDenied, path)
	}
	in, err := a.openParent(root, s, s.rel, path)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := in.Remove(filepath.Base(s.rel)); err != nil {
		return plainPathError(path, err)
	}
	return nil
}

// openParent opens the folder rel is in, to change what has that name there. Every rule is checked
// again on what was opened, so exchanging a folder on the way changes nothing any more.
func (a *fileAccess) openParent(root *os.Root, s spot, rel, path string) (*os.Root, error) {
	in, err := root.OpenRoot(filepath.Dir(rel))
	if err != nil {
		return nil, plainPathError(path, err)
	}
	if err = a.checkParent(root, in, s, filepath.Base(rel), path); err != nil {
		in.Close()
		return nil, err
	}
	return in, nil
}

func (a *fileAccess) checkParent(root, in *os.Root, s spot, name, path string) error {
	if s.g.own {
		return nil
	}
	d, err := in.Open(".")
	if err != nil {
		return plainPathError(path, err)
	}
	defer d.Close()
	if !s.g.file { // for a file the folder is the root itself
		if err := a.checkOpen(root, s, d, path); err != nil {
			return err
		}
	}
	at, err := winsys.OpenedPath(d)
	if err != nil {
		return nil // as in checkOpen
	}
	if err := a.checkTarget(filepath.Join(at, name)); err != nil {
		a.denied = true
		return err
	}
	dir, err := root.Open(".")
	if err != nil {
		return plainPathError(path, err)
	}
	defer dir.Close()
	top, err := winsys.OpenedPath(dir)
	if err == nil && s.from.offAt(s.g, filepath.Join(at, name), top) != "" {
		a.denied = true
		return fmt.Errorf("%w: %s is a folder the user switched off", errDenied, path)
	}
	return nil
}

// folder checks that a program may run in path and returns the real folder.
func (a *fileAccess) folder(path string) (string, error) {
	root, s, err := a.open(path, false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(s.rel)
	if err != nil {
		return "", plainPathError(path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", path)
	}
	return filepath.Join(root.Name(), s.rel), nil
}
