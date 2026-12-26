// Package voice is what the settings need from whatever reads aloud: the voices, a test, and the
// local model's download. The UI knows no engine; the host gives it a Host. The package has no
// widgets.
package voice

import (
	"context"
	"errors"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
)

// The languages fazai speaks, as core.Settings keeps a voice for each.
const (
	English    = "en"
	Portuguese = "pt"
)

// ErrNotDownloaded says that only the local model's download is missing. Settings then offers it
// instead of showing a problem.
var ErrNotDownloaded = errors.New("the voice model isn't downloaded")

// Voice is one voice of an engine.
type Voice struct {
	ID   string // what Settings keeps
	Name string // for people
	Lang string // BCP 47, such as "en-US" or "pt-BR"
}

// Model is what the user reads before downloading the local model.
type Model struct {
	Name    string // "Phonon 31M"
	Source  string // the host it comes from: "huggingface.co"
	Licence string // "Apache 2.0"
	Size    int64  // bytes
}

// Line is one test: text the UI wrote, with the choices of a draft that may not be saved.
type Line struct {
	Engine core.SpeakEngine
	Text   string
	Lang   string // English or Portuguese
	Voice  string // a Voice.ID, or "" for the engine's default of Lang
	Speed  int    // percent, 50 to 200
	Volume int    // percent, 1 to 100
}

// Host does the work. Only Model is called on the UI's thread and must answer from memory;
// everything else runs on other goroutines, may take long, and must end soon after ctx does.
// Errors are shown to the user, so they are in plain words.
type Host interface {
	Model() Model

	// Status is nil when engine can speak, else why not. It wraps ErrNotDownloaded when only the
	// local model's download is missing.
	Status(ctx context.Context, engine core.SpeakEngine) error
	// Voices lists the voices that are known to work offline, and counts the others in hidden.
	Voices(ctx context.Context, engine core.SpeakEngine) (voices []Voice, hidden int, err error)
	// Test says l and returns when it ended. A cancelled ctx silences it.
	Test(ctx context.Context, l Line) error

	// Downloaded reports whether the local model is on this computer.
	Downloaded(ctx context.Context) bool
	// Download gets the local model. It calls progress from its own goroutine, a few times a
	// second at most. Settings calls it only when the user pressed Download.
	Download(ctx context.Context, progress func(done, total int64)) error
	// Remove deletes the local model.
	Remove(ctx context.Context) error
}

// In returns the voices that speak lang, in their order.
func In(voices []Voice, lang string) []Voice {
	var out []Voice
	for _, v := range voices {
		if base, _, _ := strings.Cut(strings.ReplaceAll(v.Lang, "_", "-"), "-"); strings.EqualFold(base, lang) {
			out = append(out, v)
		}
	}
	return out
}
