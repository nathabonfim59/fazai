package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestExtensionDir(t *testing.T) {
	for exe, dir := range map[string]string{
		"fazai.exe":                          "extension",
		"Fazai.app/Contents/MacOS/fazai":     "Fazai.app/Contents/Resources/extension",
		"usr/bin/fazai":                      "usr/share/fazai/extension",
		"checkout/bin/fazai":                 "checkout/extension",
		"elsewhere/without/extension/fazai1": "",
	} {
		root := t.TempDir()
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real // macOS has its temporary folder behind a link
		}
		put := func(p string) {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("{}"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		put(filepath.Join(root, exe))
		want := ""
		if dir != "" {
			want = filepath.Join(root, dir)
			put(filepath.Join(want, "manifest.json"))
		}
		if got := ExtensionDir(filepath.Join(root, exe)); got != want {
			t.Errorf("%s: %q, want %q", exe, got, want)
		}
	}
}

// Every download carries the same files, and they are all that the extension names.
func TestExtensionFilesInEveryPackage(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", p))
		if os.IsNotExist(err) {
			t.Skip("not in a checkout")
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	list := regexp.MustCompile(`manifest\.json[\w.,' -]*content\.js`)
	var want []string
	for _, p := range []string{"packaging/arch/PKGBUILD.in", "scripts/macos/build.sh", "scripts/windows/build.ps1"} {
		got := strings.FieldsFunc(list.FindString(read(p)), func(r rune) bool { return strings.ContainsRune("', ", r) })
		slices.Sort(got)
		if want == nil {
			want = got
		}
		if len(got) < 2 || !slices.Equal(got, want) {
			t.Errorf("%s packs %q, want %q", p, got, want)
		}
	}
	var m struct {
		Background struct {
			Worker string `json:"service_worker"`
		} `json:"background"`
		Content []struct {
			JS []string `json:"js"`
		} `json:"content_scripts"`
	}
	if err := json.Unmarshal([]byte(read("extension/manifest.json")), &m); err != nil {
		t.Fatal(err)
	}
	used := []string{m.Background.Worker}
	for _, c := range m.Content {
		used = append(used, c.JS...)
	}
	for _, i := range regexp.MustCompile(`["'](?:\./)?([\w-]+\.js)["']`).FindAllStringSubmatch(read("extension/worker.js"), -1) {
		used = append(used, i[1])
	}
	for _, f := range used {
		if !slices.Contains(want, f) {
			t.Errorf("the extension uses %s, which no package has", f)
		}
	}
}
