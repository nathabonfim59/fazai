//go:build darwin && cgo

package autostart

/*
#cgo CFLAGS: -fobjc-arc -mmacosx-version-min=14.0
#cgo LDFLAGS: -framework Foundation -framework ServiceManagement
#include <stdlib.h>
#include "login_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// System is this app's login item.
func System() (Host, error) { return loginItem{smApp{}}, nil }

type smApp struct{}

func (smApp) bundled() bool                { return C.fz_login_bundled() != 0 }
func (smApp) status() (loginStatus, error) { return loginStatus(C.fz_login_status()), nil }
func (smApp) register() error              { return loginError("add the login item", C.fz_login_register()) }
func (smApp) unregister() error {
	return loginError("remove the login item", C.fz_login_unregister())
}
func (smApp) openSettings() error { C.fz_login_settings(); return nil }

func loginError(what string, msg *C.char) error {
	if msg == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(msg))
	return fmt.Errorf("autostart: %s: %w", what, errors.New(C.GoString(msg)))
}
