//go:build linux

package webview

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenAssetStaysInTheFolder(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for p, s := range map[string]string{filepath.Join(dir, "a.txt"): "mine", filepath.Join(out, "secret"): "secret"} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"abs": filepath.Join(out, "secret"), "folder": out, "inside": "a.txt"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "inside"} {
		fd, size, err := openAsset(dir, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		f := os.NewFile(uintptr(fd), name)
		b, err := io.ReadAll(f)
		f.Close()
		if err != nil || string(b) != "mine" || size != 4 {
			t.Errorf("%s: %q of %d, %v", name, b, size, err)
		}
	}
	for _, name := range []string{"abs", "folder/secret", "../" + filepath.Base(out) + "/secret", "/etc/passwd", "pipe", ".", "none"} {
		if fd, _, err := openAsset(dir, name); err == nil {
			syscall.Close(fd)
			t.Errorf("%s was opened", name)
		}
	}
	if _, _, err := openAsset("", "etc/passwd"); err == nil {
		t.Error("a page without a folder has files")
	}
}

func TestStatusSaysWhatIsMissing(t *testing.T) {
	lib := t.TempDir()
	if err := os.WriteFile(filepath.Join(lib, library), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LD_LIBRARY_PATH", lib)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv(sandboxOff, "")
	tool := func(name string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := Status(); got != noBwrap {
		t.Errorf("without bwrap: %q", got)
	}
	tool("bwrap")
	if got := Status(); got != noProxy {
		t.Errorf("without xdg-dbus-proxy: %q", got)
	}
	tool("xdg-dbus-proxy")
	if got := Status(); got != "" {
		t.Errorf("with everything: %q", got)
	}
	t.Setenv(sandboxOff, "1")
	if got := Status(); got != noSandbox {
		t.Errorf("without the sandbox: %q", got)
	}
}
