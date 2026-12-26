//go:build linux

package ui

import (
	"context"
	"errors"
	"log/slog"

	"github.com/nathabonfim59/fazai/internal/inputgroup"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/setup"
)

// inputGroup is the system's input group in the Setup page's terms.
type inputGroup struct{ g *inputgroup.Group }

func (i inputGroup) Standing() setup.Standing {
	switch i.g.State() {
	case inputgroup.Outside:
		return setup.StandingOutside
	case inputgroup.Waiting:
		return setup.StandingLogin
	}
	return setup.StandingFine
}

func (i inputGroup) Command() string {
	c, err := i.g.Command()
	if err != nil {
		slog.Debug("ui: the input group can't be offered", "err", err)
		return ""
	}
	return c
}

func (i inputGroup) Add(ctx context.Context) copybook.Key {
	err := i.g.Add(ctx)
	if err == nil {
		return ""
	}
	slog.Warn("ui: join the input group", "err", err)
	return groupFailure(err)
}

func groupFailure(err error) copybook.Key {
	switch {
	case errors.Is(err, inputgroup.ErrDeclined), errors.Is(err, context.DeadlineExceeded):
		return copybook.SetupGroupDeclined
	case errors.Is(err, inputgroup.ErrRefused):
		return copybook.SetupGroupRefused
	}
	return copybook.SetupGroupFailed
}
