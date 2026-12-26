//go:build windows || darwin

package winhud

import "github.com/nathabonfim59/fazai/internal/ui/webview"

// systemWeb is the web engine that comes with the system.
type systemWeb struct{}

func (systemWeb) Status() string { return webview.Status() }
func (systemWeb) Load() error    { return webview.Load() }
