package plugin

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	dataDir   string   // always allowed
	pluginDir string   // readable: the plugin's own files
	read      []string // clean absolute folders
	write     []string
	folders   []userFolder // allowed by the user one by one
	private   []string     // see checkUserFolder
	protected []string     // fazai's own folders: no permission reaches them
	programs  []string     // folders programs are started from: never written to
	links     func() []string
	only      string // in a test: nothing outside this folder is reached
	denied    bool   // something was refused by permission (see dryLoad)
}

func newFileAccess(p *Permissions, home, dataDir, pluginDir string, protected []string) *fileAccess {
	a := &fileAccess{home: home, dataDir: dataDir, pluginDir: pluginDir}
	for _, s := range p.Read {
		if d := a.expand(s); usable(s, d) {
			a.read = append(a.read, d)
		}
	}
	for _, s := range p.Write {
		if d := a.expand(s); usable(s, d) {
			a.write = append(a.write, d)
		}
	}
	for _, d := range protected {
		if d != "" {
			a.protected = append(a.protected, realPath(d))
		}
	}
	return a
}

// usable drops a folder written for another system, which expand would place in the data folder.
func usable(raw, full string) bool {
	return filepath.IsAbs(full) && (strings.HasPrefix(raw, "~/") || filepath.IsAbs(filepath.FromSlash(raw)))
}

// expand turns a path as a plugin writes it into a clean one: ~/ is the home folder, and what
// isn't absolute is in the plugin's data folder.
func (a *fileAccess) expand(p string) string {
	p = filepath.FromSlash(p)
	switch {
	case p == "~":
		return a.home
	case strings.HasPrefix(p, "~"+string(filepath.Separator)):
		return filepath.Join(a.home, p[2:])
	case filepath.IsAbs(p):
		return filepath.Clean(p)
	}
	return filepath.Join(a.dataDir, p)
}

// realPath resolves the links of as much of p as exists.
func realPath(p string) string {
	rest := ""
	for dir := filepath.Clean(p); ; {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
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

// errDenied marks a refusal by permission, as opposed to a file that isn't there.
var errDenied = errors.New("not allowed")

// find looks for the grant that covers path: the real folder it is about, and path inside it, "."
// for the folder itself.
func (a *fileAccess) find(path string, write bool) (dir, rel string, err error) {
	defer func() { a.denied = a.denied || errors.Is(err, errDenied) }()
	if path == "" || strings.ContainsRune(path, 0) {
		return "", "", errors.New("the path is empty or has a NUL character")
	}
	full := a.expand(path)
	grants := append([]string{a.dataDir}, a.write...)
	listed := a.write // by the manifest
	if !write {
		grants = append(grants, a.read...)
		listed = append(slices.Clone(a.write), a.read...)
		if a.pluginDir != "" {
			grants = append(grants, a.pluginDir)
		}
	}
	for _, f := range a.folders {
		if f.Write || !write {
			grants = append(grants, f.Path)
		}
	}
	grant := ""
	for _, g := range grants {
		if inside(g, full) && len(g) > len(grant) {
			grant = g
		}
	}
	if grant == "" {
		what := "read"
		if write {
			what = "write"
		}
		return "", "", fmt.Errorf("%w: %s is not in a folder listed in permissions.%s", errDenied, path, what)
	}
	dir = grant
	if grant != a.dataDir && grant != a.pluginDir {
		dir = realPath(grant)
		if !slices.Contains(listed, grant) {
			// Allowed by the user: it has to be the same place still.
			for _, f := range a.folders {
				if f.Path == grant && f.Real != dir {
					return "", "", fmt.Errorf("%w: %s leads somewhere else since you allowed it", errDenied, grant)
				}
			}
			if _, err := checkUserFolder(a.home, a.private, grant); err != nil {
				return "", "", err
			}
		}
		if err := a.checkGrant(grant, dir); err != nil {
			return "", "", err
		}
	}
	rel = strings.TrimPrefix(full[len(grant):], string(filepath.Separator))
	if rel == "" {
		rel = "."
	}
	if !filepath.IsLocal(rel) {
		return "", "", fmt.Errorf("%w: %s", errDenied, path)
	}
	if write {
		if err := a.checkTarget(filepath.Join(dir, rel)); err != nil {
			return "", "", err
		}
	}
	return dir, rel, nil
}

// checkTarget keeps a plugin from writing what would then run with more rights than its own: a
// program in a folder of PATH, or the code of a plugin that is used in place. target is below a
// real folder.
func (a *fileAccess) checkTarget(target string) error {
	if a.dataDir != "" && inside(a.dataDir, target) {
		return nil
	}
	real := strings.ToLower(realPath(target)) // some disks ignore upper case
	within := func(dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return inside(strings.ToLower(realPath(d)), real) })
	}
	switch {
	case within(a.programs):
		return fmt.Errorf("%w: programs are started from the folder of %s", errDenied, target)
	case a.links != nil && within(a.links()):
		return fmt.Errorf("%w: %s belongs to the code of a plugin", errDenied, target)
	}
	return nil
}

// open is find, with the folder opened. The caller closes the root.
func (a *fileAccess) open(path string, write bool) (root *os.Root, rel string, err error) {
	dir, rel, err := a.find(path, write)
	if err != nil {
		return nil, "", err
	}
	if write {
		perm := fs.FileMode(0o755)
		if dir == a.dataDir {
			perm = 0o700
		}
		if err := os.MkdirAll(dir, perm); err != nil {
			return nil, "", plainPathError(path, err)
		}
	}
	root, err = os.OpenRoot(dir)
	if err != nil {
		return nil, "", plainPathError(path, err)
	}
	return root, rel, nil
}

// checkGrant refuses a folder whose real place holds, or is in, fazai's own folders or the whole
// home folder: a plugin that could write there could give itself any permission.
func (a *fileAccess) checkGrant(grant, dir string) error {
	if a.only != "" && !inside(realPath(a.only), dir) {
		return fmt.Errorf("%w: a test reaches no files outside its own home folder, and %s is", errDenied, grant)
	}
	if inside(dir, realPath(a.home)) {
		return fmt.Errorf("%w: %s holds the whole home folder", errDenied, grant)
	}
	for _, p := range a.protected {
		if inside(dir, p) || inside(p, dir) {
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
	root, rel, err := a.open(path, false)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	f, err = root.OpenFile(rel, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, "", plainPathError(path, err)
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("it isn't a file")
	}
	if err != nil {
		f.Close()
		return nil, "", plainPathError(path, err)
	}
	return f, filepath.Join(root.Name(), rel), nil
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
	root, rel, err := a.open(path, true)
	if err != nil {
		return "", err
	}
	defer root.Close()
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
		if info.Mode()&fs.ModeSymlink == 0 || hops == 8 {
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
		if err := a.checkTarget(filepath.Join(root.Name(), rel)); err != nil {
			return "", err
		}
	}
	dir := filepath.Dir(rel)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return "", plainPathError(path, err)
	}
	tmp := filepath.Join(dir, ".fazai-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", plainPathError(path, err)
	}
	if err = fill(f); err == nil {
		err = f.Chmod(perm)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, rel)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return "", plainPathError(path, err)
	}
	return filepath.Join(root.Name(), rel), nil
}

func (a *fileAccess) stat(path string) (listedFile, error) {
	root, rel, err := a.open(path, false)
	if err != nil {
		return listedFile{}, err
	}
	defer root.Close()
	info, err := root.Stat(rel)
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
	root, rel, err := a.open(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	d, err := root.OpenFile(rel, os.O_RDONLY|openNonblock, 0)
	if err != nil {
		return nil, plainPathError(path, err)
	}
	defer d.Close()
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
		info, err := root.Stat(filepath.Join(rel, n))
		if err != nil {
			continue
		}
		out = append(out, listedFile{name: n, dir: info.IsDir(), size: info.Size(), modified: info.ModTime().Unix()})
	}
	return out, nil
}

func (a *fileAccess) exists(path string) (bool, error) {
	root, rel, err := a.open(path, false)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer root.Close()
	switch _, err := root.Stat(rel); {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return false, nil
	default:
		return false, plainPathError(path, err)
	}
}

func (a *fileAccess) remove(path string) error {
	root, rel, err := a.open(path, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if rel == "." {
		return fmt.Errorf("%w: %s is the folder the permission is for", errDenied, path)
	}
	if err := root.Remove(rel); err != nil {
		return plainPathError(path, err)
	}
	return nil
}

// folder checks that a program may run in path and returns the real folder.
func (a *fileAccess) folder(path string) (string, error) {
	root, rel, err := a.open(path, false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil {
		return "", plainPathError(path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", path)
	}
	return filepath.Join(root.Name(), rel), nil
}
