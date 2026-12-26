package browser

import (
	"os"
	"path/filepath"
)

// ExtensionDir finds the extension's files for the fazai at executable, to be loaded unpacked: beside
// it as in the Windows zip, in the macOS app, in the Linux package or in a checkout with
// bin/fazai. It returns "" when there are none.
func ExtensionDir(executable string) string {
	if real, err := filepath.EvalSymlinks(executable); err == nil {
		executable = real
	}
	bin := filepath.Dir(executable)
	for _, dir := range []string{
		filepath.Join(bin, "extension"),
		filepath.Join(bin, "..", "Resources", "extension"),
		filepath.Join(bin, "..", "share", "fazai", "extension"),
		filepath.Join(bin, "..", "extension"),
	} {
		if info, err := os.Stat(filepath.Join(dir, "manifest.json")); err == nil && info.Mode().IsRegular() {
			return dir
		}
	}
	return ""
}
