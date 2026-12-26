package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/browser"
	"github.com/nathabonfim59/fazai/internal/ownproc"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

const (
	defaultRunTimeout = 30 * time.Second
	maxRunTimeout     = 600 * time.Second
	maxRunOutput      = 8 << 20 // bytes kept of each of stdout and stderr
	maxArgs           = 1000
	maxArgBytes       = 128 << 10
)

// runner starts the programs of one plugin.
type runner struct {
	plugin  string // its id
	name    string
	rules   []commandRule
	files   *fileAccess
	environ func() []string
	run     func(context.Context, tools.Cmd) (tools.CmdResult, error)
}

type runRequest struct {
	argv    []string
	stdin   string
	cwd     string // "" is the plugin's data folder
	timeout time.Duration
}

// start checks req against the permissions and runs it. The program is found once and started by
// its full path, so what was checked is what runs.
func (r *runner) start(ctx context.Context, req runRequest) (tools.CmdResult, error) {
	if err := r.check(req.argv); err != nil {
		return tools.CmdResult{}, err
	}
	name := req.argv[0]
	path, env, err := r.resolve(name)
	if err != nil {
		return tools.CmdResult{}, err
	}
	cwd := req.cwd
	if cwd == "" {
		cwd = "."
		if err := os.MkdirAll(r.files.dataDir, 0o700); err != nil {
			return tools.CmdResult{}, plainPathError("the data folder", err)
		}
	}
	dir, err := r.files.folder(cwd)
	if err != nil {
		return tools.CmdResult{}, fmt.Errorf("cwd: %w", err)
	}
	ctx, own := ownproc.Begin(ctx, "A command of "+cleanLine(r.name, 60), r.plugin)
	defer own.End()
	rctx, cancel := ownproc.Limit(ctx, req.timeout)
	defer cancel()
	res, err := r.run(rctx, tools.Cmd{
		Argv: append([]string{path}, req.argv[1:]...), Dir: dir, Env: env, Stdin: []byte(req.stdin),
		MaxOutput: maxRunOutput, Lifetime: tools.ReapAll,
	})
	var ke *tools.GroupKillError
	switch {
	case errors.As(err, &ke):
		return res, err
	case ctx.Err() != nil:
		return res, ctx.Err()
	case rctx.Err() != nil:
		return res, fmt.Errorf("%s didn't finish within %s and was stopped", name, req.timeout)
	case err != nil:
		return res, fmt.Errorf("can't run %s: %w", name, err)
	}
	return res, nil
}

func (r *runner) check(argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("the command is empty")
	}
	if len(argv) > maxArgs {
		return fmt.Errorf("the command has more than %d arguments", maxArgs)
	}
	size := 0
	for _, a := range argv {
		if strings.ContainsRune(a, 0) || !utf8.ValidString(a) {
			return errors.New("an argument isn't valid text")
		}
		size += len(a)
	}
	if size > maxArgBytes {
		return fmt.Errorf("the command is longer than %d KB; use stdin for long text", maxArgBytes>>10)
	}
	for _, rule := range r.rules {
		if rule.allows(argv) {
			return nil
		}
	}
	return fmt.Errorf("%w: “%s” doesn't start like any command listed in permissions.commands", errDenied, cleanLine(strings.Join(argv, " "), 120))
}

// which is the path of a listed program, or "".
func (r *runner) which(name string) string {
	for _, rule := range r.rules {
		if rule[0] == name {
			p, _, _ := r.resolve(name)
			return p
		}
	}
	return ""
}

// resolve finds name in the trusted folders of PATH and returns the environment it runs with,
// whose PATH has only those folders.
func (r *runner) resolve(name string) (path string, env []string, err error) {
	env, dirs := r.environment()
	names := []string{name}
	if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
		names = []string{name + ".exe", name + ".cmd"}
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			info, err := os.Stat(p)
			if err != nil || !executable(p, info) {
				continue
			}
			if err := r.checkProgram(name, p); err != nil {
				return "", nil, err
			}
			if err := trustedProgram(p, env); err != nil {
				return "", nil, fmt.Errorf("%w: %s, or the folder it is in, can be changed by other users of this computer, or fazai can't tell", errDenied, name)
			}
			return p, env, nil
		}
	}
	return "", nil, fmt.Errorf("%s isn't installed, or isn't in a folder of PATH fazai trusts", name)
}

// realProgram is where p leads. An app execution alias of Windows can't be opened as a file, so only
// its folder is followed: see behindAlias.
func realProgram(p string) (string, error) {
	real, err := winsys.Resolve(p)
	if err == nil {
		return real, nil
	}
	if target, aerr := behindAlias(p); aerr != nil || target == p {
		return "", err
	}
	dir, err := winsys.Resolve(filepath.Dir(p))
	return filepath.Join(dir, filepath.Base(p)), err
}

// checkProgram looks at the file behind the name: a link called "notes" to bash is still bash,
// and a program the plugin could have written itself is not the one the user agreed to.
func (r *runner) checkProgram(name, p string) error {
	real, err := realProgram(p)
	if err != nil {
		return fmt.Errorf("can't resolve %s: %w", name, err)
	}
	if real, err = behindAlias(real); err != nil {
		return fmt.Errorf("can't resolve %s: %w", name, err)
	}
	if why := forbiddenProgram(real); why != "" && !multiCall[strings.TrimSuffix(filepath.Base(real), ".exe")] {
		return fmt.Errorf("%w: %s is really %s, and %s", errDenied, name, filepath.Base(real), why)
	}
	dirs := []string{r.files.dataDir}
	for _, g := range r.files.now.Load().grants { // switched off or not: it may have written there before
		if !g.write {
			continue
		}
		if dirs = append(dirs, g.path); g.real != "" {
			dirs = append(dirs, g.real)
		}
	}
	real = realPath(real) // what an alias starts
	for _, d := range dirs {
		if inside(realPath(d), real) || inside(d, p) {
			return fmt.Errorf("%w: %s is in a folder this plugin can write to", errDenied, name)
		}
	}
	return nil
}

// ownFolders are where fazai runs from, with the programs that watch over commands and speak, and the
// browser extension, wherever that is.
var ownFolders = sync.OnceValue(func() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return ownFoldersOf(exe, realPath(exe))
})

func ownFoldersOf(exes ...string) []string {
	var out []string
	for _, exe := range exes {
		dir := filepath.Dir(exe)
		out = append(out, dir, filepath.Join(dir, "..", "lib", "fazai"))
		if ext := browser.ExtensionDir(exe); ext != "" {
			out = append(out, ext)
		}
		for up := dir; up != filepath.Dir(up); up = filepath.Dir(up) {
			if strings.HasSuffix(strings.ToLower(up), ".app") {
				out = append(out, up)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// programFolders are those of PATH, trusted or not, the ones environment adds, and fazai's own.
func programFolders(environ []string, home string) []string {
	list := filepath.SplitList(systemPath())
	for _, kv := range environ {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PATH") {
			list = append(list, filepath.SplitList(v)...)
		}
	}
	if runtime.GOOS != "windows" {
		list = append(list, filepath.Join(home, ".local/bin"), "/usr/local/bin", "/opt/homebrew/bin")
	}
	list = append(list, ownFolders()...)
	return slices.DeleteFunc(list, func(d string) bool { return !filepath.IsAbs(d) })
}

// environment is an allowlist: fazai's own environment can hold API keys and tokens. Folders of
// PATH that are relative or that others can write to are left out, and the user's usual ones are
// added at the end, since a daemon started by the desktop often lacks them.
func (r *runner) environment() (env, dirs []string) {
	pathVar := ""
	for _, kv := range r.environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		key := k
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(k)
		}
		if key == "PATH" {
			pathVar = v
			continue
		}
		if envAllowed(key) {
			env = append(env, kv)
		}
	}
	if pathVar == "" {
		pathVar = systemPath()
	}
	list := filepath.SplitList(pathVar)
	if runtime.GOOS != "windows" {
		list = append(list, filepath.Join(r.files.home, ".local/bin"), "/usr/local/bin", "/opt/homebrew/bin")
	}
	for _, d := range list {
		if !filepath.IsAbs(d) || slices.Contains(dirs, filepath.Clean(d)) {
			continue
		}
		if info, err := os.Stat(d); err == nil && trustedDir(d, info) {
			dirs = append(dirs, filepath.Clean(d))
		}
	}
	return append(env, "PATH="+strings.Join(dirs, string(filepath.ListSeparator))), dirs
}

// envNames is the list run_command uses (internal/tools keeps its own unexported).
var envNames = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`HOME USER LOGNAME SHELL LANG LANGUAGE TZ TMPDIR
		WAYLAND_DISPLAY DISPLAY NIRI_SOCKET SWAYSOCK HYPRLAND_INSTANCE_SIGNATURE DBUS_SESSION_BUS_ADDRESS XDG_RUNTIME_DIR XDG_SESSION_TYPE
		XDG_CURRENT_DESKTOP XDG_SESSION_DESKTOP XDG_DATA_DIRS XDG_CONFIG_DIRS XDG_DATA_HOME
		XDG_CONFIG_HOME XDG_CACHE_HOME XDG_STATE_HOME`) {
		m[n] = true
	}
	if runtime.GOOS == "windows" {
		for _, n := range strings.Fields(`PATHEXT SYSTEMROOT SYSTEMDRIVE WINDIR OS USERPROFILE USERNAME
			USERDOMAIN HOMEDRIVE HOMEPATH APPDATA LOCALAPPDATA PROGRAMDATA PROGRAMFILES PROGRAMFILES(X86)
			PROGRAMW6432 COMMONPROGRAMFILES COMMONPROGRAMFILES(X86) COMMONPROGRAMW6432 PUBLIC TEMP TMP
			NUMBER_OF_PROCESSORS PROCESSOR_ARCHITECTURE`) {
			m[n] = true
		}
	}
	return m
}()

func envAllowed(name string) bool {
	if envNames[name] {
		return true
	}
	if !strings.HasPrefix(name, "LC_") {
		return false
	}
	for _, s := range []string{"TOKEN", "SECRET", "PASS", "CREDENTIAL", "KEY"} {
		if strings.Contains(strings.ToUpper(name), s) {
			return false
		}
	}
	return true
}
