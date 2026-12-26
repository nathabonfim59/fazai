//go:build darwin && cgo

package system

/*
#cgo CFLAGS: -fobjc-arc -mmacosx-version-min=14.0 -Wall
#cgo LDFLAGS: -mmacosx-version-min=14.0 -framework AVFoundation -framework Foundation
#include <stdlib.h>
#include "system_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"github.com/nathabonfim59/fazai/internal/speech"
)

const (
	applePoll    = 20 * time.Millisecond
	appleBegin   = 10 * time.Second
	appleConfirm = 3 * time.Second
)

const errNoApple = errNoVoices("macOS has no voice fazai can use. Add one in System Settings, Accessibility, Read & Speak")

// apple speaks through AVSpeechSynthesizer, which plays the sound itself.
type apple struct{}

func newPlayer() player { return apple{} }

func (a apple) status(ctx context.Context) error {
	cs, _, err := a.voices(ctx)
	if err == nil && len(cs) == 0 {
		err = errNoApple
	}
	return err
}

func (apple) voices(context.Context) ([]candidate, int, error) {
	list := C.fz_voice_list()
	if list == nil {
		return nil, 0, errors.New("macOS didn't list its voices")
	}
	defer C.free(unsafe.Pointer(list))
	cs, hidden := appleVoices(C.GoString(list))
	return cs, hidden, nil
}

func (a apple) speak(stop, kill context.Context, u speech.Utterance) error {
	cs, _, err := a.voices(stop)
	if err != nil {
		return err
	}
	v, err := choose(cs, u, errNoApple)
	if err != nil {
		return err
	}
	if stop.Err() != nil {
		return speech.ErrStopped
	}
	id, text := C.CString(v.ID), C.CString(u.Text)
	defer C.free(unsafe.Pointer(id))
	defer C.free(unsafe.Pointer(text))
	switch C.fz_voice_speak(id, text, C.float(appleRate(speedOf(u))), C.float(float32(volumeOf(u))/100)) {
	case C.FZ_VOICE_OK:
	case C.FZ_VOICE_MISSING:
		return fmt.Errorf("the voice “%s” isn't installed", v.Name)
	default:
		return errors.New("macOS couldn't play the voice")
	}
	tick := time.NewTicker(applePoll)
	defer tick.Stop()
	end := time.After(appleBegin + longest(u.Text))
	stopped := stop.Done()
	for {
		select {
		case <-kill.Done():
			C.fz_voice_rest()
			return errUnsure
		case <-stopped:
			stopped = nil // once
			C.fz_voice_stop()
			end = time.After(appleConfirm)
		case <-end:
			C.fz_voice_rest()
			if stop.Err() != nil {
				return errUnsure
			}
			return errors.New("the macOS voice didn't finish")
		case <-tick.C:
			if C.fz_voice_busy() != 0 {
				continue
			}
			if stop.Err() == nil {
				return nil
			}
			if stopped == nil {
				return speech.ErrStopped
			}
		}
	}
}

func (apple) rest() { C.fz_voice_rest() }
