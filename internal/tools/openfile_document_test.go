//go:build !windows

package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// A drive without Unix permissions marks everything executable: real pictures must still open,
// and nothing else may.
func TestOpenFileExecutableDocument(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, body string
		ok         bool
	}{
		{"a.png", "\x89PNG\r\n\x1a\nrest", true},
		{"a.pdf", "%PDF-1.7\n", true},
		{"a.webp", "RIFF\x00\x00\x00\x00WEBPVP8 ", true},
		{"a.mp4", "\x00\x00\x00\x18ftypmp42", true},
		{"plain", "hello", false},
		{"fake.png", "echo hello", false},
		{"script.png", "#!/bin/sh\n", false},
		{"program.png", "\x7fELF\x02\x01\x01", false},
		{"picture.sh", "\x89PNG\r\n\x1a\nrest", false},
		{"other.webp", "RIFF\x00\x00\x00\x00XXXX", false},
	} {
		p := filepath.Join(dir, c.name)
		if err := os.WriteFile(p, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := checkOpenTarget(p); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}
