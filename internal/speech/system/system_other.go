//go:build (!linux && !windows && !darwin) || (darwin && !cgo)

package system

import (
	"context"
	"errors"

	"github.com/nathabonfim59/fazai/internal/speech"
)

var errNotBuilt = errors.New("the system voice isn't in this build of fazai")

// absent stands in where fazai can't reach the system's voices: other systems, and macOS when fazai
// was built without cgo.
type absent struct{}

func newPlayer() player { return absent{} }

func (absent) status(context.Context) error { return errNotBuilt }
func (absent) voices(context.Context) ([]candidate, int, error) {
	return nil, 0, errNotBuilt
}
func (absent) speak(context.Context, context.Context, speech.Utterance) error { return errNotBuilt }
func (absent) rest()                                                          {}
