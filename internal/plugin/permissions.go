package plugin

import (
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// pluginTools in front of an id, in permissions.tools, stands for all the tools of that plugin.
const pluginTools = "plugin:"

func (p *Permissions) check() error {
	total := 0
	for _, l := range []struct {
		name  string
		items []string
		check func(string) error
	}{
		{"http", p.HTTP, func(s string) error { _, err := parseHostRule(s); return err }},
		{"commands", p.Commands, func(s string) error { _, err := parseCommandRule(s); return err }},
		{"secrets", p.Secrets, checkSecretName},
		{"read", p.Read, checkFolder},
		{"write", p.Write, checkFolder},
		{"tools", p.Tools, func(s string) error {
			if id, ok := strings.CutPrefix(s, pluginTools); ok {
				return CheckID(id)
			}
			if s != "*" && !toolPattern.MatchString(s) {
				return errors.New("is not a tool name")
			}
			return nil
		}},
	} {
		seen := map[string]bool{}
		for _, s := range l.items {
			total++
			if s == "" || strings.TrimSpace(s) != s || !plainText(s) || utf8.RuneCountInString(s) > maxPermission {
				return fmt.Errorf("permissions.%s: %q is empty, too long or has spaces or invisible characters around it", l.name, clip(s, 60))
			}
			if err := l.check(s); err != nil {
				return fmt.Errorf("permissions.%s: %q %w", l.name, s, err)
			}
			if seen[s] {
				return fmt.Errorf("permissions.%s: %q is listed twice", l.name, s)
			}
			seen[s] = true
		}
	}
	if total > maxPermissions {
		return fmt.Errorf("permissions: %d entries, at most %d are allowed", total, maxPermissions)
	}
	return nil
}

func checkSecretName(s string) error {
	if !secretPattern.MatchString(s) {
		return errors.New("must be letters, digits and _, not starting with a digit")
	}
	return nil
}

// checkFolder accepts ~/… and absolute folders. The home folder itself and the disk's root are
// too much to agree to in one line, and would hold fazai's own files too.
func checkFolder(s string) error {
	rest, home := strings.CutPrefix(s, "~/")
	switch {
	case home:
	case filepath.IsAbs(s):
		rest = s[len(filepath.VolumeName(s)):]
	case strings.HasPrefix(s, "/") || len(s) > 2 && s[1] == ':':
		return nil // a folder of another system: harmless, never matches here
	default:
		return errors.New("must start with ~/ or be a full path")
	}
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == filepath.Separator })
	if len(parts) == 0 {
		return errors.New("is too broad: name a folder inside it")
	}
	for _, p := range parts {
		if p == ".." || p == "." {
			return errors.New("can't have . or .. in it")
		}
	}
	return nil
}

// keys is the grant in a canonical form, one string per permission.
func (p *Permissions) keys() []string {
	var out []string
	add := func(kind string, items []string) {
		for _, s := range items {
			out = append(out, kind+":"+s)
		}
	}
	add("http", p.HTTP)
	add("commands", p.Commands)
	add("secrets", p.Secrets)
	add("read", p.Read)
	add("write", p.Write)
	add("tools", p.Tools)
	if p.UI {
		out = append(out, "ui")
	}
	if p.HTML {
		out = append(out, "html")
	}
	if p.Ask {
		out = append(out, "ask")
	}
	slices.Sort(out)
	return out
}

// covered reports whether everything in want was agreed to.
func covered(granted, want []string) bool {
	for _, w := range want {
		switch {
		case slices.Contains(granted, w):
		case strings.HasPrefix(w, "tools:") && slices.Contains(granted, "tools:*"):
		case coveredPath(granted, w):
		default:
			return false
		}
	}
	return true
}

// coveredPath knows that writing includes reading, and a folder what is a file of that name.
func coveredPath(granted []string, want string) bool {
	kind, path, _ := strings.Cut(want, ":")
	for _, g := range map[string][]string{"read": {"write"}, "write-file": {"write"}, "read-file": {"read", "write", "write-file"}}[kind] {
		if slices.Contains(granted, g+":"+path) {
			return true
		}
	}
	return false
}

// toolMeans says what tools let a plugin do. Tools that share a sentence are one line for the user,
// so a sentence may say more than one tool alone can do, never less.
var toolMeans = func() map[string]string {
	m := map[string]string{}
	for what, names := range map[string]string{
		"See your screen": "screenshot",
		"See your open windows and what is in them":                     "windows elements",
		"Click, type and press keys in your apps":                       "click double_click right_click move drag scroll click_element set_text type_text press_keys",
		"Bring windows to the front, and open apps, links and files":    "focus_window launch_app open_url open_file",
		"Read what you copied":                                          "clipboard_get",
		"Replace what you copied":                                       "clipboard_set",
		"See your browser's tabs and read the pages in them":            "browser_tabs browser_snapshot browser_text browser_screenshot browser_wait",
		"Open, change and close browser tabs, and click and type there": "browser_activate browser_open browser_close browser_navigate browser_click browser_fill browser_select browser_press browser_scroll",
		"Run any command on this computer, asking as fazai does":        "run_command",
		"Draw on your screen":                                           "annotate clear_annotations",
	} {
		for n := range strings.FieldsSeq(names) {
			m[n] = what
		}
	}
	return m
}()

// Sentences says each permission in plain words.
func (p *Permissions) Sentences() []string {
	var out []string
	// One line for each kind, naming everything in it.
	add := func(before string, items []string, after string) {
		if len(items) > 0 {
			out = append(out, before+strings.Join(items, ", ")+after)
		}
	}
	add("Reach ", p.HTTP, " on the network")
	add("Run without asking, with anything after it: ", inQuotes(p.Commands), "")
	add("Read files in ", p.Read, "")
	add("Read, change and delete files in ", p.Write, "")
	for _, s := range p.Secrets {
		out = append(out, "Use the secret "+s+", once you set it")
	}
	for _, s := range p.Tools {
		if s == "*" {
			out = append(out, "Use every fazai tool: see the screen, click, type and the rest")
			continue
		}
		if id, ok := strings.CutPrefix(s, pluginTools); ok {
			out = append(out, "Use the tools of the plugin "+id)
			continue
		}
		what, ok := toolMeans[s]
		if !ok {
			what = "Use fazai's " + s + " tool"
		}
		if !slices.Contains(out, what) {
			out = append(out, what)
		}
	}
	if p.UI {
		out = append(out, "Show its own screens")
	}
	if p.HTML {
		out = append(out, "Show its own HTML pages, if “Custom HTML screens” is on in the settings")
	}
	if p.Ask {
		out = append(out, "Start a request to the agent when you use its screen")
	}
	return out
}

func inQuotes(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = "“" + s + "”"
	}
	return out
}

// hostRule is one parsed http permission.
type hostRule struct {
	host     string // lower case; for a wildcard, what follows "*."
	port     int
	wildcard bool
	local    bool // http on this computer
}

func parseHostRule(s string) (hostRule, error) {
	if rest, ok := strings.CutPrefix(s, "http://"); ok {
		host, port, ok := strings.Cut(rest, ":")
		if !ok || (host != "localhost" && host != "127.0.0.1") {
			return hostRule{}, errors.New("must be http://localhost:PORT or http://127.0.0.1:PORT; other hosts are reached over https, listed without a scheme")
		}
		n, err := parsePort(port)
		return hostRule{host: host, port: n, local: true}, err
	}
	if strings.ContainsAny(s, "/@?#[]") {
		return hostRule{}, errors.New("must be a host such as api.example.com, without a scheme or path")
	}
	r := hostRule{port: 443}
	host, port, hasPort := strings.Cut(strings.ToLower(s), ":")
	if hasPort {
		n, err := parsePort(port)
		if err != nil {
			return hostRule{}, err
		}
		r.port = n
	}
	r.host, r.wildcard = strings.CutPrefix(host, "*.")
	if a, err := netip.ParseAddr(r.host); err == nil {
		if r.wildcard || !publicAddr(a) {
			return hostRule{}, errors.New("is an address on a private network")
		}
		return r, nil
	}
	if r.host == "localhost" || strings.HasSuffix(r.host, ".localhost") {
		return hostRule{}, errors.New("must be written http://localhost:PORT")
	}
	if !validHost(r.host) {
		return hostRule{}, errors.New("must be a full host name such as api.example.com")
	}
	return r, nil
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != s {
		return 0, errors.New("has a port that isn't 1 to 65535")
	}
	return n, nil
}

// validHost accepts an ASCII DNS name of at least two labels, whose last isn't a number (a
// resolver could read 127.1 as an address).
func validHost(h string) bool {
	labels := strings.Split(h, ".")
	if len(h) > 253 || len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range []byte(l) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return false
			}
		}
	}
	last := labels[len(labels)-1]
	return last[0] < '0' || last[0] > '9'
}

func (r hostRule) allows(scheme, host string, port int) bool {
	if port != r.port || (scheme == "http") != r.local {
		return false
	}
	if r.wildcard {
		return strings.HasSuffix(host, "."+r.host)
	}
	return host == r.host
}

// commandRule is one parsed commands permission: the first words a command must have.
type commandRule []string

func parseCommandRule(s string) (commandRule, error) {
	f := strings.Fields(s)
	if strings.Join(f, " ") != s {
		return nil, errors.New("must have single spaces between its words")
	}
	if strings.ContainsAny(f[0], `/\:~$`) || f[0][0] == '-' || f[0][0] == '.' {
		return nil, errors.New("must start with the name of a program, not a path")
	}
	if why := forbiddenProgram(f[0]); why != "" {
		return nil, errors.New("can't be allowed: " + why + ". Use fazai.call(\"run_command\", …), which asks the user")
	}
	return f, nil
}

func (r commandRule) allows(argv []string) bool {
	return len(argv) >= len(r) && slices.Equal(argv[:len(r)], []string(r))
}

// forbiddenPrograms run other programs or code given in their arguments, so allowing a prefix of
// one would allow everything. No such list can be complete: many ordinary programs have an option
// that runs a command (git, tar, ffmpeg plugins…), which is why a permission is shown to the user
// as the exact words it allows.
var forbiddenPrograms = func() map[string]string {
	m := map[string]string{}
	for why, names := range map[string]string{
		"it is a shell": "sh bash rbash dash ash zsh fish ksh mksh pdksh csh tcsh elvish nu xonsh oil osh ysh rc es " +
			"pwsh powershell cmd command busybox toybox",
		"it runs programs as another user": "sudo sudoedit doas su pkexec run0 runuser setpriv gosu kdesu gksu runas",
		"it is an interpreter": "python pypy ipython node nodejs deno bun tsx ts-node perl raku ruby irb php lua luajit " +
			"tclsh wish expect awk gawk mawk nawk osascript wscript cscript mshta java jshell groovy scala kotlin " +
			"r rscript julia guile racket sbcl clisp emacs vim vi nvim view ex ed gdb lldb erl escript elixir iex " +
			"ghci runghc octave gnuplot m4 dc sqlite3 make gmake cmake ninja just task go cargo dotnet jq-shell",
		"it runs other programs": "env xargs parallel find fd fdfind nohup nice ionice chrt taskset timeout gtimeout stdbuf " +
			"setsid time watch entr script unbuffer flock chroot unshare nsenter bwrap firejail flatpak-spawn " +
			"systemd-run machinectl systemd-nspawn at batch crontab start-stop-daemon daemonize ssh sshpass mosh " +
			"tmux screen npx pnpx bunx uvx uv pipx npm pnpm yarn poetry rye nix nix-shell nix-env docker podman " +
			"distrobox toolbox kubectl strace ltrace perf rlwrap socat nc ncat netcat rundll32 regsvr32 " +
			"wsl conhost forfiles schtasks wmic msiexec setarch linux32 linux64 dbus-run-session exec eval open-vt openvt " +
			"xterm foot kitty alacritty wezterm ghostty konsole gnome-terminal niri swaymsg hyprctl sway i3-msg fazai",
	} {
		for _, n := range strings.Fields(names) {
			m[n] = why
		}
	}
	return m
}()

// forbiddenProgram says why a program can't be listed, or "". It looks at the name without its
// extension, version ("python3.13") or upper case.
func forbiddenProgram(name string) string {
	n := strings.ToLower(filepath.Base(name))
	for _, ext := range []string{".exe", ".com", ".cmd", ".bat", ".ps1"} {
		n = strings.TrimSuffix(n, ext)
	}
	if why := forbiddenPrograms[n]; why != "" {
		return why
	}
	base := strings.TrimRight(n, "0123456789.-")
	base = strings.TrimSuffix(base, "-")
	return forbiddenPrograms[base]
}

// multiCall names programs that act as whatever they were started as: a link to one of them is
// judged by its own name.
var multiCall = map[string]bool{"busybox": true, "toybox": true}

// fold makes paths comparable: Windows ignores case.
func foldPath(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

// inside reports whether path is dir or below it. Both are clean and absolute.
func inside(dir, path string) bool {
	d, p := foldPath(dir), foldPath(path)
	if d == p {
		return true
	}
	if !strings.HasSuffix(d, string(filepath.Separator)) {
		d += string(filepath.Separator)
	}
	return strings.HasPrefix(p, d)
}
