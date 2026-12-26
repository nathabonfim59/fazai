package svg

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
}

// Whoever wants to know what the program is made of runs resvg/build.sh --check, which ends in the
// same hash.
func TestProgramIsTheOneWrittenDown(t *testing.T) {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	code, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprintf("%x  resvg.wasm\n", sha256.Sum256(code)), read(t, "resvg", "resvg.wasm.sha256"); got != want {
		t.Errorf("resvg.wasm.gz holds %swant %srun resvg/build.sh", got, want)
	} else if docs := read(t, "..", "..", "..", "docs", "development.md"); !strings.Contains(docs, got[:64]) {
		t.Errorf("docs/development.md doesn't name the hash %s", got[:64])
	}
}

// The licences are written by scripts/notices.py. Its full check needs Rust, so an update without
// it is noticed here.
func TestNoticesNameTheVersions(t *testing.T) {
	notices := read(t, "THIRD-PARTY-NOTICES.txt")
	for name, from := range map[string]struct{ text, version string }{
		"wazero":                    {read(t, "..", "..", "..", "go.mod"), `github\.com/tetratelabs/wazero v(\S+)`},
		"resvg":                     {read(t, "resvg", "Cargo.lock"), `name = "resvg"\nversion = "(.+)"`},
		"the Rust standard library": {read(t, "resvg", "rust-toolchain.toml"), `channel = "(.+)"`},
	} {
		v := regexp.MustCompile(from.version).FindStringSubmatch(from.text)
		if v == nil {
			t.Fatalf("no version of %s", name)
		}
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name+" "+v[1]) + `: `).MatchString(notices) {
			t.Errorf("the notices don't name %s %s: run scripts/notices.py", name, v[1])
		}
	}
}
