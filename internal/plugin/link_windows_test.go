package plugin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func makeJunction(to, at string) error {
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.FromSlash(at), filepath.FromSlash(to)).CombinedOutput(); err != nil {
		return fmt.Errorf("junction: %w %s", err, out)
	}
	return nil
}

// junction needs no privilege, unlike a link.
func junction(t *testing.T, to, at string) {
	t.Helper()
	if err := makeJunction(to, at); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(at) })
}
