package config

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

func TestValidateShortcuts(t *testing.T) {
	for v, ok := range map[string]bool{"": true, "off": true, "ctrl+shift+f9": true, "ctrl+alt+enter": false, "enter": false, "x+y": false} {
		talk, typed := core.DefaultSettings(), core.DefaultSettings()
		talk.TalkShortcut, typed.TypeShortcut = v, v
		if (Validate(talk) == nil) != ok || (Validate(typed) == nil) != ok {
			t.Errorf("%q: %v, %v", v, Validate(talk), Validate(typed))
		}
	}
}
