//go:build !windows

package plugin

import (
	"errors"
	"testing"
)

func makeJunction(_, _ string) error { return errors.New("only Windows has junctions") }

func junction(t *testing.T, to, at string) { t.Fatal(makeJunction(to, at)) }

func onWine() bool { return false }
