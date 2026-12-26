package winsys

import (
	"os"
	"strings"
)

// Where a path really leads, on every system. The files beside this one ask the system:
//
//   - Resolve follows every link to the real path.
//   - OpenedPath is where an open file is, by its handle.
//   - PlaceID and OpenedID tell a folder from another one put in its place.
//   - OwnShare tells a share of the network that is on this computer.
//
// NotPlain is about the text alone. It takes the system as an argument, to be tested everywhere.

// NotPlain says why a path, full or relative, isn't in the plain form of its system, or "". Windows
// has many more names for a file than the one people know, and rules about folders go by that one.
// computer is the name of this one.
func NotPlain(goos, p, computer string) string {
	if goos != "windows" {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	rest := p
	switch {
	case strings.HasPrefix(p, `\\?\`), strings.HasPrefix(p, `\\.\`), strings.HasPrefix(p, `\??\`):
		return `is a name for programs: write it as C:\…`
	case strings.HasPrefix(p, `\\`):
		f := strings.SplitN(p[2:], `\`, 3)
		if len(f) < 2 || f[0] == "" || f[1] == "" {
			return "isn't a full path"
		}
		if thisComputer(f[0], computer) {
			return `is another name for a folder of this computer: write it as C:\…`
		}
		rest = strings.Join(f[1:], `\`)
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
		case isDeviceName(part):
			return "has a name in it that Windows keeps for a device"
		}
	}
	return ""
}

// thisComputer reports a name in \\host\share that leads back here. One that only the network knows
// to be this computer is noticed by OwnShare.
func thisComputer(host, computer string) bool {
	host = strings.ToLower(host)
	host, _, _ = strings.Cut(host, "@") // a port, for WebDAV
	first, _, _ := strings.Cut(host, ".")
	return host == "localhost" || host == "0.0.0.0" || strings.HasPrefix(host, "127.") || strings.Contains(host, "--1.ipv6-literal") ||
		host == "wsl$" || host == "wsl.localhost" || // Linux on this computer, which has its drives under /mnt
		computer != "" && strings.EqualFold(first, computer)
}

// ComputerName is the name of this computer, without a domain.
func ComputerName() string {
	name, _ := os.Hostname()
	first, _, _ := strings.Cut(name, ".")
	return first
}
