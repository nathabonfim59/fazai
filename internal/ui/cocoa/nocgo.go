//go:build darwin && !cgo

package cocoa

import (
	"time"

	"github.com/nathabonfim59/fazai/internal/ui/webview/webkit"
)

// Without cgo every call fails, so the package still compiles for `make cross`.

func Available() error { return ErrUnavailable }
func OnMain() bool     { return false }
func Uptime() uint64   { return 0 }

func Start(Handler) error          { return ErrUnavailable }
func Run() error                   { return ErrUnavailable }
func Stop()                        {}
func Finish()                      {}
func Signal()                      {}
func SetTimer(time.Duration) error { return ErrUnavailable }
func StopTimer() error             { return ErrUnavailable }
func Screens() ([]Screen, error)   { return nil, ErrUnavailable }
func Windows() ([]Window, error)   { return nil, ErrUnavailable }

// Font is never made in this build.
type Font struct{}

func NewFont(FontSpec) (*Font, error)                      { return nil, ErrUnavailable }
func (*Font) Close()                                       {}
func (*Font) Width(string) (float64, error)                { return 0, ErrUnavailable }
func (*Font) Draw([]byte, int, int, float64, string) error { return ErrUnavailable }

// Image is never made in this build.
type Image struct{}

func NewImage([]byte, int, int) (*Image, error) { return nil, ErrUnavailable }
func (*Image) Close()                           {}
func (*Image) Pixels() ([]byte, error)          { return nil, ErrUnavailable }

// Panel is never made in this build.
type Panel struct{}

func NewPanel(func(Pointer)) (*Panel, error)        { return nil, ErrUnavailable }
func (*Panel) Present([]byte, int, int, Rect) error { return ErrUnavailable }
func (*Panel) Show(bool) (bool, int, error)         { return false, 0, ErrUnavailable }
func (*Panel) IgnoreMouse(bool) (bool, error)       { return false, ErrUnavailable }
func (*Panel) Hit() (bool, error)                   { return false, ErrUnavailable }
func (*Panel) Describe(bool, string) error          { return ErrUnavailable }
func (*Panel) Close()                               {}

func Announce(string) error { return ErrUnavailable }

// StatusItem is never made in this build.
type StatusItem struct{}

func NewStatusItem(MenuEvents) (*StatusItem, error) { return nil, ErrUnavailable }
func (*StatusItem) SetIcon(Icon) error              { return ErrUnavailable }
func (*StatusItem) Cancel()                         {}
func (*StatusItem) Close()                          {}

// HotKey is never made in this build.
type HotKey struct{}

func NewHotKey(Key, func(bool, uint64, bool)) (*HotKey, error) { return nil, ErrUnavailable }
func (*HotKey) Close() error                                   { return nil }
func SystemHas(Key) bool                                       { return false }

// Prompt is never made in this build.
type Prompt struct{}

func NewPrompt(PromptLook, PromptEvents) (*Prompt, error) { return nil, ErrUnavailable }
func (*Prompt) Show(Rect, bool) (bool, int, error)        { return false, 0, ErrUnavailable }
func (*Prompt) Hide() (bool, bool, error)                 { return false, false, ErrUnavailable }
func (*Prompt) SetTheme(Theme) error                      { return ErrUnavailable }
func (*Prompt) Clear() error                              { return ErrUnavailable }
func (*Prompt) Close()                                    {}

// Form is never made in this build.
type Form struct{}

func (*Form) Record(bool) {}

func NewForm(string, float64, float64, float64, float64, FormEvents) (*Form, error) {
	return nil, ErrUnavailable
}
func (*Form) Add(Control) error                  { return ErrUnavailable }
func (*Form) Set(int, ControlState) error        { return ErrUnavailable }
func (*Form) SetRows(int, []string, int) error   { return ErrUnavailable }
func (*Form) Place(int, Rect) error              { return ErrUnavailable }
func (*Form) SetBody(float64, float64) error     { return ErrUnavailable }
func (*Form) Size() (float64, float64)           { return 0, 0 }
func (*Form) TextWidth(int) float64              { return 0 }
func (*Form) TextHeight(int, float64) float64    { return 0 }
func (*Form) Metrics() (float64, float64)        { return 0, 0 }
func (*Form) Focus(int)                          {}
func (*Form) Remove(int) error                   { return ErrUnavailable }
func (*Form) Slide(int, int, int, string) error  { return ErrUnavailable }
func (*Form) Describe(int, string, string) error { return ErrUnavailable }
func (*Form) Order([]int) error                  { return ErrUnavailable }
func (*Form) SetTheme(Theme) error               { return ErrUnavailable }
func (*Form) Focused() int                       { return 0 }
func (*Form) Scroll(float64) (float64, float64)  { return 0, 0 }
func (*Form) Show(bool, bool) (bool, int, error) { return false, 0, ErrUnavailable }
func (*Form) Hide() (bool, bool, error)          { return false, false, ErrUnavailable }
func (*Form) Close()                             {}
func (*Prompt) Key() bool                        { return false }
func (*Form) Key() bool                          { return false }

// Measure needs AppKit's fonts.
func Measure(ControlKind, string, float64) (w, h float64) { return 0, 0 }

// OpenPanel is never made in this build.
type OpenPanel struct{}

func NewOpenPanel(bool, string, string, func([]string)) (*OpenPanel, error) {
	return nil, ErrUnavailable
}
func (*OpenPanel) Show() (bool, int, error)  { return false, 0, ErrUnavailable }
func (*OpenPanel) Hide() (bool, bool, error) { return false, false, ErrUnavailable }
func (*OpenPanel) SetTheme(Theme) error      { return ErrUnavailable }
func (*OpenPanel) Close()                    {}

// View is never made in this build.
type View struct{}

func NewView(ViewKind, ViewEvents) (*View, error)      { return nil, ErrUnavailable }
func (*View) Present([]byte, int, int, Rect) error     { return ErrUnavailable }
func (*View) Open(Rect) error                          { return ErrUnavailable }
func (*View) SetTitle(string) error                    { return ErrUnavailable }
func (*View) SetLight(bool) error                      { return ErrUnavailable }
func (*View) Show(bool, bool) (bool, int, bool, error) { return false, 0, false, ErrUnavailable }
func (*View) IgnoreMouse(bool) (bool, error)           { return false, ErrUnavailable }
func (*View) Hit() (bool, error)                       { return false, ErrUnavailable }
func (*View) Key() bool                                { return false }
func (*View) Size() (float64, float64, float64)        { return 0, 0, 0 }
func (*View) Close()                                   {}

func (*View) NewWeb(webkit.Settings, webkit.Events) (webkit.Web, error) { return nil, ErrUnavailable }

// PrepareWeb needs WebKit.
func PrepareWeb(string, string) error { return ErrUnavailable }

func Looks() (dark, reduced, contrast bool) { return false, false, false }
func MainScreen() int                       { return -1 }
func CopyText(string) error                 { return ErrUnavailable }
