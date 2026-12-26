package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Rules about the names of files and folders, for each system. They look at the text alone and take
// the system as an argument, so that all of them are tested everywhere. What a name really leads to
// is looked at in files.go.

// split takes a full path apart: the drive or share, and the names below it. Windows takes both
// slashes. The volume a Mac keeps the user's files on is also in sight as a folder of the system's.
func split(goos, p string) (vol string, parts []string) {
	sep := "/"
	if goos == "windows" {
		p, sep = strings.ReplaceAll(p, "/", `\`), `\`
		switch {
		case strings.HasPrefix(p, `\\`):
			f := strings.SplitN(p[2:], sep, 3)
			vol, p = `\\`+strings.Join(f[:min(2, len(f))], sep), strings.Join(f[min(2, len(f)):], "")
		case len(p) > 1 && p[1] == ':':
			vol, p = p[:2], p[2:]
		}
	}
	for part := range strings.SplitSeq(p, sep) {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if goos == "darwin" && len(parts) > 3 && strings.EqualFold(strings.Join(parts[:3], sep), "System/Volumes/Data") {
		parts = parts[3:]
	}
	return vol, parts
}

// below gives the names between dir and path, and whether path is dir or in it. Upper case doesn't
// matter where the usual disk ignores it, nor with loose.
func below(goos, dir, path string, loose bool) ([]string, bool) {
	if dir == "" {
		return nil, false
	}
	same := func(a, b string) bool { return a == b }
	if loose || goos == "windows" || goos == "darwin" {
		same = strings.EqualFold
	}
	dv, d := split(goos, dir)
	pv, p := split(goos, path)
	if !same(dv, pv) || len(p) < len(d) || !slices.EqualFunc(d, p[:len(d)], same) {
		return nil, false
	}
	return p[len(d):], true
}

// inside reports whether path is dir or below it. Both are clean and absolute.
func inside(dir, path string) bool {
	_, ok := below(runtime.GOOS, dir, path, false)
	return ok
}

func samePath(a, b string) bool { return inside(a, b) && inside(b, a) }

// tilde shortens a path in the home folder for people, as their system writes it.
func tilde(home, path string) string {
	if rel, ok := below(runtime.GOOS, home, path, false); home != "" && ok && len(rel) > 0 {
		sep := string(filepath.Separator)
		return "~" + sep + strings.Join(rel, sep)
	}
	return path
}

// oddName says why a path, full or relative, is one fazai doesn't take on goos, or "". Windows has
// many more names for a file than the one people know, and the rules about private folders go by
// that one.
func oddName(goos, p string, computer string) string {
	if goos != "windows" {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	rest := p
	switch {
	case strings.HasPrefix(p, `\\?\`), strings.HasPrefix(p, `\\.\`), strings.HasPrefix(p, `\??\`):
		return "is a name for programs: write it as C:\\…"
	case strings.HasPrefix(p, `\\`):
		vol, parts := split(goos, p)
		host, share, _ := strings.Cut(vol[2:], `\`)
		if host == "" || share == "" {
			return "isn't a full path"
		}
		if thisComputer(host, computer) {
			return "is another name for a folder of this computer: write it as C:\\…"
		}
		rest = strings.Join(append([]string{share}, parts...), `\`)
	case strings.HasPrefix(p, `\`):
		return "doesn't say which drive it is on"
	case len(p) > 1 && p[1] == ':':
		if len(p) == 2 || p[2] != '\\' {
			return "isn't a full path"
		}
		rest = p[3:]
	}
	for part := range strings.SplitSeq(rest, `\`) {
		switch {
		case part == "" || part == "." || part == "..":
		case strings.ContainsAny(part, `<>:"|?*`) || strings.ContainsFunc(part, func(r rune) bool { return r < ' ' }):
			return "has a character in it that names can't have"
		case strings.HasSuffix(part, ".") || strings.HasSuffix(part, " "):
			return "has a name in it that ends in a dot or a space"
		case isDevice(part):
			return "has a name in it that Windows keeps for a device"
		}
	}
	return ""
}

// thisComputer reports a name in \\host\share that leads back here. One that only the network knows
// to be this computer is noticed when the folder is opened: see loopback.
func thisComputer(host, computer string) bool {
	host = strings.ToLower(host)
	host, _, _ = strings.Cut(host, "@") // a port, for WebDAV
	first, _, _ := strings.Cut(host, ".")
	return host == "localhost" || host == "0.0.0.0" || strings.HasPrefix(host, "127.") || strings.Contains(host, "--1.ipv6-literal") ||
		host == "wsl$" || host == "wsl.localhost" || // Linux on this computer, which has its drives under /mnt
		computer != "" && strings.EqualFold(first, computer)
}

func isDevice(name string) bool {
	name, _, _ = strings.Cut(name, ".")
	name = strings.ToLower(strings.TrimRight(name, " "))
	switch name {
	case "con", "prn", "aux", "nul", "conin$", "conout$":
		return true
	}
	port, ok := strings.CutPrefix(name, "com")
	if !ok {
		port, ok = strings.CutPrefix(name, "lpt")
	}
	return ok && len([]rune(port)) == 1 && strings.ContainsAny(port, "0123456789¹²³")
}

func computerName() string {
	name, _ := os.Hostname()
	first, _, _ := strings.Cut(name, ".")
	return first
}

// checkName refuses a path by its name alone.
func checkName(p string) error {
	if why := oddName(runtime.GOOS, p, computerName()); why != "" {
		return fmt.Errorf("%w: %s %s", errDenied, p, why)
	}
	return nil
}

// checkFolder accepts ~/… and full paths, of any system: a plugin is the same everywhere, and a
// path of another system gives nothing. The home folder itself and the root of a disk or share are
// too much to agree to in one line, and would hold fazai's own files too.
func checkFolder(s string) error {
	rest, home := strings.CutPrefix(s, "~/")
	switch {
	case home:
	case strings.HasPrefix(s, `\`), len(s) > 1 && s[1] == ':', strings.HasPrefix(s, "//"):
		if why := oddName("windows", s, computerName()); why != "" {
			return errors.New(why)
		}
		_, parts := split("windows", s)
		rest = strings.Join(parts, "/")
	case strings.HasPrefix(s, "/"):
		rest = s
	default:
		return errors.New("must start with ~/ or be a full path")
	}
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return errors.New("is too broad: name a folder inside it")
	}
	for _, p := range parts {
		if strings.Trim(p, ". ") == "" { // Windows also takes "... " for ".."
			return errors.New("can't have . or .. in it")
		}
	}
	return nil
}

// systemPlaces hold the system's files, not the user's.
var systemPlaces = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/nix", "/opt", "/proc", "/root", "/run", "/sbin",
	"/sys", "/usr", "/var", "/system", "/library", "/applications", "/private", "/cores", "/lost+found",
}

// windowsPlaces are the same on any drive: Windows can be on another one than C.
var windowsPlaces = []string{
	"windows", "windows.old", "$windows.~bt", "$windows.~ws", "$winreagent", "$recycle.bin", "system volume information",
	"program files", "program files (x86)", "programdata", "recovery", "boot", "efi", "perflogs", "config.msi", "msocache",
	"documents and settings",
}

// sharedPlaces are too broad themselves; a folder in them is fine.
var sharedPlaces = []string{"/tmp", "/private/tmp", "/mnt", "/media", "/run/media", "/volumes", "/home", "/users"}

// secretNames keep keys, passwords and sessions, wherever they are.
var secretNames = []string{
	".ssh", ".gnupg", ".gpg", ".aws", ".azure", ".kube", ".docker", ".gcloud", ".oci", ".password-store", ".mozilla",
	".thunderbird", ".pki", ".vault-token", ".1password", ".bitwarden", "keyrings", "keychains", "kwalletd",
}

const (
	whyBroad    = "is too broad: name a folder inside it"
	whyPrograms = "is where programs keep settings, sessions and keys"
	whyOthers   = "holds files of fazai or of other programs"
	whySystem   = "belongs to the system"
)

// offLimitsName says why no plugin gets dir, or "", by its name. homes and private can have the same
// folder under more names than one. Upper case never matters here: some disks ignore it.
func offLimitsName(goos string, homes, private []string, dir string) string {
	within := func(p string) bool { _, ok := below(goos, p, dir, true); return ok }
	holds := func(p string) bool { _, ok := below(goos, dir, p, true); return ok }
	vol, parts := split(goos, dir)
	low := make([]string, len(parts))
	for i, p := range parts {
		low[i] = strings.ToLower(p)
	}
	inHome := false
	for _, h := range homes {
		if holds(h) {
			return whyBroad
		}
		rel, ok := below(goos, h, dir, true)
		if !ok {
			continue
		}
		inHome = true
		first := strings.ToLower(rel[0])
		switch {
		case strings.HasPrefix(first, "."), first == "snap" && goos == "linux",
			goos == "windows" && (first == "appdata" || strings.HasPrefix(first, "ntuser.")):
			return whyPrograms
		case first == "library" && goos == "darwin" &&
			(len(rel) < 2 || !strings.EqualFold(rel[1], "Mobile Documents") && !strings.EqualFold(rel[1], "CloudStorage")):
			return whyPrograms
		}
	}
	for _, p := range private {
		if within(p) || holds(p) {
			return whyOthers
		}
	}
	for _, p := range low {
		if slices.Contains(secretNames, p) {
			return "is where keys or passwords are kept"
		}
	}
	if len(parts) == 0 {
		return whyBroad
	}
	if goos == "windows" {
		if strings.HasPrefix(vol, `\\`) || inHome {
			return ""
		}
		switch {
		case slices.Contains(windowsPlaces, low[0]):
			return whySystem
		case low[0] == "users" && len(low) == 1:
			return whyBroad
		case low[0] == "users" && len(low) > 2 && low[2] == "appdata":
			return whyPrograms // of another user
		}
		return ""
	}
	if slices.ContainsFunc(sharedPlaces, func(p string) bool { return within(p) && holds(p) }) {
		return whyBroad
	}
	if inHome || within("/run/media") || within("/private/tmp") || within("/var/home") || within("/private/var/folders") {
		return ""
	}
	if slices.ContainsFunc(systemPlaces, within) {
		return whySystem
	}
	return ""
}
