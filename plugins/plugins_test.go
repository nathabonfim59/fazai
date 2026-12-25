package plugins

import (
	"bytes"
	"io/fs"
	"os/exec"
	"strings"
	"testing"
)

// TestLogic runs the plugins' own logic in testdata/run.lua, against a stand-in for the host.
// host_test.go runs all of them in the real one.
func TestLogic(t *testing.T) {
	lua, err := exec.LookPath("lua5.5")
	if err != nil {
		t.Skip("lua5.5 isn't installed")
	}
	if out, err := exec.Command(lua, "testdata/run.lua", ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestEmbedded(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
		for _, f := range []string{"plugin.json", "main.lua"} {
			if _, err := fs.Stat(FS, e.Name()+"/"+f); err != nil {
				t.Error(err)
			}
		}
	}
	if got, want := strings.Join(names, " "), "automations browser canvas gallery notes ttb"; got != want {
		t.Errorf("embedded: %s, want %s", got, want)
	}
}

// A plugin can only load its own files, so four of them carry the same text.lua.
func TestSharedTextIsTheSame(t *testing.T) {
	want, err := fs.ReadFile(FS, "automations/text.lua")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"canvas", "gallery", "notes"} {
		if got, _ := fs.ReadFile(FS, p+"/text.lua"); !bytes.Equal(got, want) {
			t.Errorf("%s/text.lua differs from automations/text.lua", p)
		}
	}
}
