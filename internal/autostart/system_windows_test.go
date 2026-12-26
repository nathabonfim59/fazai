package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// The registry itself, in a key of the test's own: never the one Windows starts programs from.
func TestUserRegistry(t *testing.T) {
	root := fmt.Sprintf(`Software\fazai-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		for _, k := range []string{`\Approved\Run`, `\Approved\StartupFolder`, `\Approved`, `\Run`, ``} {
			if err := missing(registry.DeleteKey(registry.CURRENT_USER, root+k)); err != nil {
				t.Errorf("delete %s: %v", k, err)
			}
		}
	})
	u := userRegistry{run: root + `\Run`, approval: root + `\Approved\`, name: runValue, folder: t.TempDir()}
	r := &runKey{reg: u, exe: `C:\fazai.exe`}
	approve := func(key, name string, b byte) {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, root+`\Approved\`+key, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		defer k.Close()
		if err := k.SetBinaryValue(name, []byte{b, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
	}
	want(t, r, false, Plain)
	set(t, r, false)
	set(t, r, true)
	want(t, r, true, Plain)
	approve("Run", runValue, 3)
	want(t, r, false, Plain)
	set(t, r, true)
	want(t, r, true, Plain)
	set(t, r, false)
	want(t, r, false, Plain)

	link := filepath.Join(u.folder, "fazai - Shortcut.lnk")
	if err := os.WriteFile(link, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := want(t, r, true, Elsewhere); st.Detail != link {
		t.Errorf("detail %q", st.Detail)
	}
	approve("StartupFolder", "fazai - Shortcut.lnk", 3)
	want(t, r, false, Plain)
}
