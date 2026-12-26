// Command typecheck reads the Go code of the macOS build, tests included, as a Mac's compiler
// would: with cgo on. "go vet" for macOS on another system runs with cgo off and so skips every
// file that talks to macOS. Run it in the repository, on Linux with a C compiler:
//
//	go run ./scripts/macos/typecheck
//
// It uses nothing of Apple's: the few names our C headers take from the system's are declared in
// headers/, by us. So it knows what Go calls in C, but the Objective-C files themselves are only
// compiled on a Mac.
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed headers
var headers embed.FS

// target is a Mac whose C types have the sizes they have on the computer this runs on.
var target = append(os.Environ(), "GOOS=darwin", "GOARCH=amd64", "CGO_ENABLED=1", "GOWORK=off")

// pkg is what go list says about a package.
type pkg struct {
	ImportPath, Dir, ForTest     string
	Standard                     bool
	GoFiles, CgoFiles, CgoCFLAGS []string
	ImportMap                    map[string]string
	Error                        *struct{ Err string }
}

type checker struct {
	tmp  string
	fset *token.FileSet
	done map[string]*types.Package
	bad  int
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "typecheck:", err)
		os.Exit(1)
	}
}

func run(patterns []string) error {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	tmp, err := os.MkdirTemp("", "fazai-typecheck-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := os.CopyFS(tmp, headers); err != nil {
		return err
	}
	list := exec.Command("go", append([]string{"list", "-e", "-deps", "-test", "-json"}, patterns...)...)
	list.Env, list.Stderr = target, os.Stderr
	out, err := list.StdoutPipe()
	if err != nil {
		return err
	}
	if err := list.Start(); err != nil {
		return err
	}
	c := &checker{tmp: tmp, fset: token.NewFileSet(), done: map[string]*types.Package{"unsafe": types.Unsafe}}
	ours, withC := 0, 0
	for d := json.NewDecoder(out); ; { // each package comes after those it imports
		var p pkg
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return fmt.Errorf("read go list: %w", err)
		}
		if p.ImportPath == "unsafe" || strings.HasSuffix(p.ImportPath, ".test") {
			continue // the second is a main function go makes up
		}
		if err := c.check(p); err != nil {
			return fmt.Errorf("%s: %w", p.ImportPath, err)
		}
		if !p.Standard {
			if ours++; len(p.CgoFiles) > 0 {
				withC++
			}
		}
	}
	if err := list.Wait(); err != nil {
		return fmt.Errorf("go list: %w", err)
	}
	if c.bad > 0 {
		return fmt.Errorf("%d errors", c.bad)
	}
	if withC == 0 {
		return errors.New("no package with cgo was found")
	}
	fmt.Printf("%d packages, %d of them with cgo, are fine for macOS\n", ours, withC)
	return nil
}

func (c *checker) fault(err error) {
	c.bad++
	fmt.Fprintln(os.Stderr, err)
}

func (c *checker) check(p pkg) error {
	if p.Error != nil && !p.Standard {
		c.fault(errors.New(p.Error.Err))
	}
	var files []string
	for _, f := range p.GoFiles {
		files = append(files, abs(p.Dir, f))
	}
	switch {
	case len(p.CgoFiles) == 0:
	case p.Standard: // Go's own needs a Mac's headers, and is right anyway
		for _, f := range p.CgoFiles {
			files = append(files, abs(p.Dir, f))
		}
	default:
		made, err := c.cgo(p)
		if err != nil {
			c.fault(err)
			return nil
		}
		files = append(files, made...)
	}
	var parsed []*ast.File
	for _, f := range files {
		a, err := parser.ParseFile(c.fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			c.fault(err)
			return nil
		}
		parsed = append(parsed, a)
	}
	conf := types.Config{
		Importer: importer(func(path string) (*types.Package, error) {
			if to := p.ImportMap[path]; to != "" {
				path = to
			}
			if got := c.done[path]; got != nil {
				return got, nil
			}
			return nil, fmt.Errorf("%s wasn't read", path)
		}),
		Sizes:            types.SizesFor("gc", "amd64"),
		IgnoreFuncBodies: p.Standard,
		FakeImportC:      p.Standard,
		Error: func(err error) {
			if !p.Standard {
				c.fault(err)
			}
		},
	}
	path, _, _ := strings.Cut(p.ImportPath, " ") // "p [p.test]" is p with its tests
	c.done[p.ImportPath], _ = conf.Check(path, c.fset, parsed, nil)
	return nil
}

// cgo has Go's own tool turn a package's files into plain Go.
func (c *checker) cgo(p pkg) ([]string, error) {
	dir, err := os.MkdirTemp(c.tmp, "cgo-")
	if err != nil {
		return nil, err
	}
	args := []string{"tool", "cgo", "-objdir", dir, "-importpath", strings.Fields(p.ImportPath)[0], "--"}
	args = append(args, "-I"+p.Dir, "-I"+dir, "-I"+filepath.Join(c.tmp, "headers"), "-Wno-deprecated")
	for _, f := range p.CgoCFLAGS { // the others are for a Mac's compiler
		if strings.HasPrefix(f, "-D") || strings.HasPrefix(f, "-I") {
			args = append(args, f)
		}
	}
	cmd := exec.Command("go", append(args, p.CgoFiles...)...)
	cc := filepath.Join(c.tmp, "cc")
	if err := os.WriteFile(cc, []byte(compiler), 0o700); err != nil {
		return nil, err
	}
	cmd.Dir, cmd.Env = p.Dir, append(target, "CC="+cc)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("cgo in %s: %w\n%s", p.ImportPath, err, out)
	}
	made, err := filepath.Glob(filepath.Join(dir, "*.cgo1.go"))
	return append(made, filepath.Join(dir, "_cgo_gotypes.go")), err
}

// compiler is the system's, without the options for the Mac's processor.
const compiler = `#!/bin/bash
args=()
while (($#)); do
	case $1 in
	-arch) shift ;;
	-m64) ;;
	*) args+=("$1") ;;
	esac
	shift
done
exec cc "${args[@]}"
`

func abs(dir, f string) string {
	if filepath.IsAbs(f) {
		return f
	}
	return filepath.Join(dir, f)
}

type importer func(string) (*types.Package, error)

func (f importer) Import(path string) (*types.Package, error) { return f(path) }
