package setup

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/nathabonfim59/fazai/internal/desktop/compositor"
)

// CurrentKeymap is the keymap of the compositor fazai runs in.
var CurrentKeymap = sync.OnceValue(func() Keymap {
	return KeymapFor(compositor.Find(os.Getenv).Name, func(file string) bool {
		dir, err := os.UserConfigDir()
		if err != nil {
			return false
		}
		_, err = os.Stat(filepath.Join(dir, file))
		return err == nil
	})
})
