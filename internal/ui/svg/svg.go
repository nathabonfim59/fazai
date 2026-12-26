// Package svg draws SVG pictures the same way on every system, without giving the file anything
// to work with. The renderer is resvg (Apache-2.0 or MIT) compiled to WebAssembly from the folder
// resvg, run by wazero (Apache-2.0), which is pure Go. The program imports nothing: it knows no
// files, no network and no clock, and it runs no scripts. Its memory and its time are bounded here.
package svg

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"runtime"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

//go:embed resvg.wasm.gz
var packed []byte

const (
	maxSide  = 8192
	maxPages = 512 << 20 / 65536 // 512 MB
	maxTime  = 20 * time.Second
	// slowArea is the most pixels drawn where the program is interpreted, some 25 times slower
	// than compiled: beyond it a full screen would take many seconds. The view stretches the rest.
	slowArea = 1600 * 1000
)

var (
	// ErrBroken is a file that can't be read as an SVG, or one too deep or large to draw.
	ErrBroken = errors.New("the SVG can't be drawn")
	// ErrSlow is a file that took too long.
	ErrSlow = errors.New("the SVG takes too long to draw")
)

type engine struct {
	run    wazero.Runtime
	module wazero.CompiledModule
	slow   bool // interpreted
}

// one picture at a time: each may use the whole memory.
var one sync.Mutex

// macOS' hardened runtime, which fazai is signed with and needs no exception from, refuses
// machine code made while running, so the program is interpreted there.
var start = sync.OnceValues(func() (*engine, error) { return newEngine(runtime.GOOS == "darwin") })

func newEngine(slow bool) (*engine, error) {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("svg: %w", err)
	}
	code, err := io.ReadAll(z)
	if err != nil {
		return nil, fmt.Errorf("svg: %w", err)
	}
	conf := wazero.NewRuntimeConfig()
	if slow {
		conf = wazero.NewRuntimeConfigInterpreter()
	}
	ctx := context.Background()
	run := wazero.NewRuntimeWithConfig(ctx, conf.WithMemoryLimitPages(maxPages).WithCloseOnContextDone(true))
	module, err := run.CompileModule(ctx, code)
	if err != nil {
		run.Close(ctx)
		return nil, fmt.Errorf("svg: %w", err)
	}
	return &engine{run, module, slow}, nil
}

// Render draws data as large as fits in w×h, premultiplied, or smaller where that would be slow.
func Render(ctx context.Context, data []byte, w, h int) (*image.RGBA, error) {
	one.Lock()
	defer one.Unlock()
	e, err := start()
	if err != nil {
		return nil, err
	}
	return e.render(ctx, data, w, h, maxTime)
}

func (e *engine) render(ctx context.Context, data []byte, w, h int, limit time.Duration) (*image.RGBA, error) {
	if len(data) == 0 || w <= 0 || h <= 0 {
		return nil, ErrBroken
	}
	w, h = min(w, maxSide), min(h, maxSide)
	if area := float64(w) * float64(h); e.slow && area > slowArea {
		by := math.Sqrt(slowArea / area)
		w, h = max(1, int(float64(w)*by)), max(1, int(float64(h)*by))
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := e.draw(ctx, data, fontsFor(data), w, h)
	if err != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("%w: %w", ErrSlow, ctx.Err())
	}
	return out, err
}

func moduleConfig() wazero.ModuleConfig { return wazero.NewModuleConfig().WithName("") }

func (e *engine) draw(ctx context.Context, data []byte, fonts []font, w, h int) (*image.RGBA, error) {
	// A new instance each time: nothing of one picture is there for the next.
	m, err := e.run.InstantiateModule(ctx, e.module, moduleConfig())
	if err != nil {
		return nil, fmt.Errorf("svg: %w", err)
	}
	defer m.Close(context.Background())
	for _, f := range fonts {
		at, err := put(ctx, m, f.data)
		if err != nil {
			return nil, err
		}
		if _, err := m.ExportedFunction("font").Call(ctx, at, uint64(len(f.data)), uint64(f.kind)); err != nil {
			return nil, fmt.Errorf("%w: a font: %w", ErrBroken, err)
		}
	}
	at, err := put(ctx, m, data)
	if err != nil {
		return nil, err
	}
	res, err := m.ExportedFunction("render").Call(ctx, at, uint64(len(data)), uint64(w), uint64(h))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBroken, err)
	}
	if len(res) != 1 || uint32(res[0]) == 0 {
		return nil, ErrBroken
	}
	p := uint32(res[0])
	head, ok := m.Memory().Read(p, 8)
	if !ok {
		return nil, ErrBroken
	}
	ow, oh := int(binary.LittleEndian.Uint32(head)), int(binary.LittleEndian.Uint32(head[4:]))
	if ow < 1 || oh < 1 || ow > w || oh > h {
		return nil, ErrBroken
	}
	pix, ok := m.Memory().Read(p+8, uint32(ow*oh*4))
	if !ok {
		return nil, ErrBroken
	}
	return &image.RGBA{Pix: bytes.Clone(pix), Stride: ow * 4, Rect: image.Rect(0, 0, ow, oh)}, nil
}

// put copies b into the program's memory.
func put(ctx context.Context, m api.Module, b []byte) (uint64, error) {
	res, err := m.ExportedFunction("room").Call(ctx, uint64(len(b)))
	if err != nil {
		return 0, fmt.Errorf("%w: no room: %w", ErrBroken, err)
	}
	if len(res) != 1 || !m.Memory().Write(uint32(res[0]), b) {
		return 0, ErrBroken
	}
	return res[0], nil
}
