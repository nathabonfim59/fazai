//go:build !linux && !windows && !(darwin && cgo)

package autostart

import "errors"

// System is nothing in this build.
func System() (Host, error) {
	return nil, errors.New("autostart: this build can't start fazai at login")
}
