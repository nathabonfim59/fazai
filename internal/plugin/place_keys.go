package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Places no plugin gets, and places it may not write to. The lists are the same on every system: a
// plugin is too, and a name that means nothing on one does no harm there.

// keyPlaces, below the home folder, hold keys, passwords or the profiles of browsers, or are
// fazai's own. secretNames has those with a name that says so wherever it is.
var keyPlaces = places(`
	.config/fazai|.local/state/fazai|.local/share/fazai|.cache/fazai
	Library/Application Support/fazai|Library/Caches/fazai|AppData/Roaming/fazai|AppData/Local/fazai

	.config/google-chrome|.config/google-chrome-beta|.config/google-chrome-unstable|.config/chromium|.config/BraveSoftware
	.config/microsoft-edge|.config/microsoft-edge-beta|.config/microsoft-edge-dev|.config/vivaldi|.config/opera
	.config/net.imput.helium|.config/mozilla|.config/zen|.config/librewolf|.zen|.librewolf|.waterfox|.floorp
	.config/qutebrowser|.local/share/qutebrowser|.config/epiphany|.local/share/epiphany|.config/thunderbird
	.var/app/com.google.Chrome|.var/app/com.google.ChromeDev|.var/app/org.chromium.Chromium|.var/app/com.brave.Browser
	.var/app/com.microsoft.Edge|.var/app/com.vivaldi.Vivaldi|.var/app/com.opera.Opera|.var/app/org.mozilla.firefox
	.var/app/org.mozilla.Thunderbird|.var/app/app.zen_browser.zen|.var/app/io.gitlab.librewolf-community
	.var/app/com.onepassword.OnePassword|.var/app/com.bitwarden.desktop|.var/app/org.keepassxc.KeePassXC
	snap/firefox|snap/chromium|snap/brave|snap/opera|snap/vivaldi|snap/thunderbird|snap/bitwarden|snap/1password

	Library/Safari|Library/Cookies|Library/HTTPStorages|Library/WebKit|Library/Thunderbird|Library/Passwords
	Library/Containers/com.apple.Safari|Library/Group Containers/2BUA8C4S2C.com.1password
	Library/Application Support/Google/Chrome|Library/Application Support/Google/Chrome Beta
	Library/Application Support/Google/Chrome Canary|Library/Application Support/Chromium
	Library/Application Support/BraveSoftware|Library/Application Support/Microsoft Edge|Library/Application Support/Vivaldi
	Library/Application Support/com.operasoftware.Opera|Library/Application Support/Firefox|Library/Application Support/zen
	Library/Application Support/librewolf|Library/Application Support/Arc|Library/Application Support/net.imput.helium
	Library/Application Support/1Password|Library/Application Support/Bitwarden|Library/Application Support/KeePassXC
	Library/Application Support/com.apple.TCC

	AppData/Local/Google/Chrome|AppData/Local/Google/Chrome Beta|AppData/Local/Google/Chrome SxS|AppData/Local/Chromium
	AppData/Local/BraveSoftware|AppData/Local/Microsoft/Edge|AppData/Local/Vivaldi|AppData/Local/imput
	AppData/Local/Mozilla|AppData/Roaming/Mozilla|AppData/Roaming/Thunderbird|AppData/Roaming/zen|AppData/Local/zen
	AppData/Roaming/librewolf|AppData/Local/librewolf|AppData/Roaming/Opera Software|AppData/Local/Opera Software
	AppData/Roaming/Microsoft/Credentials|AppData/Local/Microsoft/Credentials|AppData/Roaming/Microsoft/Crypto
	AppData/Roaming/Microsoft/Protect|AppData/Local/Microsoft/Protect|AppData/Roaming/Microsoft/Vault
	AppData/Local/Microsoft/Vault|AppData/Roaming/Microsoft/SystemCertificates|AppData/Local/Microsoft/TokenBroker
	AppData/Local/Microsoft/IdentityCache|AppData/Local/1Password|AppData/Roaming/1Password|AppData/Roaming/Bitwarden
	AppData/Roaming/Bitwarden CLI|AppData/Roaming/KeePassXC|AppData/Roaming/KeePass|AppData/Roaming/gnupg
	AppData/Roaming/gcloud|AppData/Roaming/GitHub CLI

	.config/1Password|.config/op|.config/Bitwarden|.config/Bitwarden CLI|.config/keepassxc|.config/gh|.config/gcloud
	.config/hub|.config/rclone|.config/sops|.config/age|.config/doctl|.config/containers
	.local/share/keyrings|.local/share/kwalletd|.local/share/gnupg|.local/share/password-store|.local/share/pki
`)

// startAnywhere hold what the system or a program runs by itself, wherever a folder of that name is.
var startAnywhere = places(`
	.config/autostart|.config/systemd|.config/environment.d|.local/share/systemd|.local/share/dbus-1
	.local/share/applications|Library/LaunchAgents|Library/LaunchDaemons|Microsoft/Windows/Start Menu
	WindowsPowerShell|Documents/PowerShell|PowerShell/Modules|PowerShell/Scripts
`)

// startInHome are the same, but only in the home folder: elsewhere the names mean nothing.
var startInHome = places(`
	.config/autostart|.config/systemd|.config/environment.d|.local/share/systemd|.local/share/dbus-1
	.local/share/applications|.config/autostart-scripts|.config/plasma-workspace|.config/fish|.config/nushell
	.config/powershell|.config/niri|.config/sway|.config/hypr|.config/i3|.config/git|.config/nvim
	.local/share/nautilus/scripts|.local/share/kio/servicemenus|.local/bin|Applications

	.profile .bashrc .bash_profile .bash_login .bash_logout .bash_aliases .zshrc .zshenv .zprofile .zlogin .zlogout
	.kshrc .cshrc .tcshrc .login .inputrc .xprofile .xinitrc .xsession .xsessionrc .xserverrc .pam_environment
	.gitconfig .vimrc .ideavimrc .emacs .emacs.d .vim .tmux.conf .screenrc .hammerspoon

	Library/LaunchAgents|Library/LaunchDaemons|Library/StartupItems|Library/Scripts|Library/Services
	Library/Application Scripts|Library/Input Methods|Library/QuickLook|Library/Spotlight|Library/PreferencePanes
	Library/Screen Savers|Library/Workflows

	AppData/Roaming/Microsoft/Windows/Start Menu|AppData/Roaming/Microsoft/Word/STARTUP
	AppData/Roaming/Microsoft/Excel/XLSTART|AppData/Roaming/Microsoft/AddIns|AppData/Roaming/Microsoft/Templates
	Documents/WindowsPowerShell|Documents/PowerShell
`)

// userDirs are where the environment can put what is otherwise in these folders of the home folder.
var userDirs = places(".config .local/share .local/state .cache AppData/Roaming AppData/Local")

// placeName is one name of the lists: as it is written on disk, and its parts in lower case.
type placeName struct {
	path string
	low  []string
}

// places reads a list. On a line with | the names can have spaces.
func places(text string) []placeName {
	var out []placeName
	for line := range strings.Lines(text) {
		names := strings.Fields(line)
		if strings.Contains(line, "|") {
			names = strings.Split(strings.TrimSpace(line), "|")
		}
		for _, n := range names {
			out = append(out, placeName{filepath.FromSlash(n), strings.Split(strings.ToLower(n), "/")})
		}
	}
	return out
}

// has reports whether the names of place come one after the other somewhere in parts.
func has(parts, place []string) bool {
	for i := range parts {
		if hasPrefix(parts[i:], place) {
			return true
		}
	}
	return false
}

func hasPrefix(list, prefix []string) bool {
	return len(list) >= len(prefix) && slices.Equal(list[:len(prefix)], prefix)
}

func lowered(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.ToLower(p)
	}
	return out
}

const (
	whyKeys      = "is where keys, passwords or the profile of a browser are kept"
	whyHoldsKeys = "holds places with keys, passwords or browser profiles: name a folder inside it"
)

// keyName says why a plugin can't have the folder with these names, or "". inHome is the names from
// the home folder on, nil when it isn't in there.
func keyName(parts, inHome []string) string {
	if slices.ContainsFunc(lowered(parts), func(p string) bool { return slices.Contains(secretNames, p) }) {
		return whyKeys
	}
	low := lowered(inHome)
	if len(low) == 0 {
		return ""
	}
	for _, k := range keyPlaces {
		if hasPrefix(low, k.low) {
			return whyKeys
		}
	}
	for _, k := range keyPlaces {
		if hasPrefix(k.low, low) {
			return whyHoldsKeys
		}
	}
	return ""
}

// spots are where place, from one of the lists that start in the home folder, can be on this
// computer. private is as in checkUserFolder.
func (p placeName) spots(home string, private []string) []string {
	out := []string{filepath.Join(home, p.path)}
	for _, d := range userDirs {
		if len(p.low) > len(d.low) && hasPrefix(p.low, d.low) {
			for _, dir := range private {
				out = append(out, filepath.Join(dir, p.path[len(d.path):]))
			}
		}
	}
	return out
}

// keyLimits says why no plugin gets the folder path, which leads to real, whatever plugin.json
// says, or "". Like offLimits it goes by the names and by what the folders are.
func keyLimits(home string, private []string, path, real string) string {
	at := chainOf(real)
	names := []string{path, real}
	if rel, ok := at.from(home); ok {
		names = append(names, filepath.Join(home, rel))
	}
	for _, n := range names {
		_, parts := split(runtime.GOOS, n)
		if len(parts) == 0 {
			return whyBroad
		}
		if slices.ContainsFunc(sharedPlaces, func(p string) bool { return strings.EqualFold(p, "/"+strings.Join(parts, "/")) }) {
			return whyBroad
		}
		var inHome []string
		for _, h := range []string{home, realPath(home)} {
			if rel, ok := below(runtime.GOOS, h, n, true); ok {
				if len(rel) == 0 {
					return whyBroad
				}
				inHome = rel
			}
		}
		if why := keyName(parts, inHome); why != "" {
			return why
		}
	}
	if at.holds(home) {
		return whyBroad
	}
	spots := spotsOf(&keySpots, keyPlaces, home, private)
	if slices.ContainsFunc(spots, at.isIn) {
		return whyKeys
	}
	if slices.ContainsFunc(spots, func(s chain) bool { return s.isIn(at) }) {
		return whyHoldsKeys
	}
	return ""
}

// isIn reports whether c is the folder place, or in it.
func (c chain) isIn(place chain) bool {
	return len(place.on) > 0 && place.on[0].path == place.path &&
		slices.ContainsFunc(c.on, func(d spotOnDisk) bool { return os.SameFile(d.info, place.on[0].info) })
}

// spotCache keeps which places of a list are on this disk: there are many, and every use of a file
// asks.
type spotCache struct {
	mu   sync.Mutex
	of   string
	at   time.Time
	list []chain
}

var keySpots, startSpots spotCache

// lookAgain forgets the places of keys that were found: what the user agrees to is judged by the disk
// as it is then.
func lookAgain() {
	keySpots.mu.Lock()
	keySpots.of = ""
	keySpots.mu.Unlock()
}

func spotsOf(c *spotCache, list []placeName, home string, private []string) []chain {
	c.mu.Lock()
	defer c.mu.Unlock()
	of := strings.Join(append([]string{home}, private...), "\x00")
	if c.of == of && time.Since(c.at) < 10*time.Second {
		return c.list
	}
	c.of, c.at, c.list = of, time.Now(), nil
	for _, p := range list {
		for _, s := range p.spots(home, private) {
			if _, err := os.Stat(s); err == nil {
				c.list = append(c.list, chainOf(realPath(s)))
			}
		}
	}
	return c.list
}

// startsItself reports whether a file at target, a real path, would be run or read by a program
// without anybody asking for it.
func startsItself(home string, private []string, target string) bool {
	_, parts := split(runtime.GOOS, target)
	low := lowered(parts)
	name := low[max(0, len(low)-1):]
	if len(name) > 0 && (strings.HasSuffix(name[0], ".desktop") || strings.HasSuffix(name[0], "profile.ps1")) {
		return true
	}
	if slices.ContainsFunc(startAnywhere, func(p placeName) bool { return has(low, p.low) }) {
		return true
	}
	chain := chainOf(target)
	for _, h := range []string{home, realPath(home)} {
		if rel, ok := below(runtime.GOOS, h, target, true); ok &&
			slices.ContainsFunc(startInHome, func(p placeName) bool { return hasPrefix(lowered(rel), p.low) }) {
			return true
		}
	}
	return slices.ContainsFunc(spotsOf(&startSpots, startInHome, home, private), chain.isIn)
}
