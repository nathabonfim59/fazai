package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
)

// open_file hands a document to its default app. Opening a program, a script or anything that
// installs or redirects (a shortcut, a package) would run code of the file's choosing without the
// question run_command always asks, so those are refused: by name, by execute bit and by content.

const (
	maxOpenPath = 4096
	sniffLen    = 512 // bytes read to recognize a program
)

// runExt are the file types that some system runs, installs, mounts or follows instead of showing.
// It is one list for every system: a .exe opens in Wine on Linux and a .jar runs anywhere.
var runExt = extSet(`
	sh bash zsh fish ksh csh tcsh dash nu exp run bin elf out appimage desktop kdelnk
	deb rpm snap flatpak flatpakref flatpakrepo apk so o ko wasm
	py pyw pyc pyo pyz pyzw rb rbw pl pm php phar lua tcl tk groovy js jse mjs cjs jar jnlp class ahk au3
	command tool terminal term scpt scptd applescript app pkg mpkg dmg webloc inetloc fileloc ftploc
	mailloc afploc vncloc mobileconfig configprofile shortcut dylib safariextz
	exe com scr pif bat cmd btm msi msp mst msix msixbundle appx appxbundle appinstaller application
	appref-ms dll ocx cpl sys drv xll lnk url scf shb shs hta htc chm hlp msc reg inf ins isp job gadget
	ps1 ps1xml ps2 ps2xml psc1 psc2 psd1 psm1 vb vbe vbs vbp ws wsc wsf wsh sct
	settingcontent-ms library-ms search-ms searchconnector-ms theme themepack deskthemepack
	diagcab diagcfg diagpkg xbap rdp ade adp mde mda accde accda iso img vhd vhdx
`)

// bundleExt are the folders macOS runs or installs rather than opening in Finder.
var bundleExt = extSet(`
	app appex bundle plugin framework kext xpc service prefpane saver component osax scptd workflow
	action pkg mpkg wdgt qlgenerator mdimporter systemextension
`)

func extSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, e := range strings.Fields(s) {
		m["."+e] = true
	}
	return m
}

// lowerExt is path's file type; spaces and dots after it, which some systems drop, don't hide it.
func lowerExt(path string) string {
	return strings.ToLower(filepath.Ext(strings.TrimRight(filepath.Base(path), ". ")))
}

// programMagic are the first bytes of formats a system runs or follows.
var programMagic = []string{
	"\x7fELF", "MZ", "#!", "\xef\xbb\xbf#!", "\x00asm",
	"\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", // Mach-O
	"\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf", "\xbe\xba\xfe\xca", "\xbf\xba\xfe\xca", // universal Mach-O, Java class
	"L\x00\x00\x00\x01\x14\x02\x00", // Windows shortcut
}

// looksRunnable recognizes a program by its first bytes, whatever it is called: Linux desktops
// pick the app by content when the name says nothing.
func looksRunnable(head []byte) bool {
	for _, m := range programMagic {
		if bytes.HasPrefix(head, []byte(m)) {
			return true
		}
	}
	// A zip whose first entry is META-INF/ is a Java program, not a document.
	if bytes.HasPrefix(head, []byte("PK\x03\x04")) && len(head) > 30 && bytes.HasPrefix(head[30:], []byte("META-INF/")) {
		return true
	}
	return bytes.HasPrefix(head, []byte("[Desktop Entry]")) || bytes.Contains(head, []byte("\n[Desktop Entry]"))
}

// looksDocument recognizes pictures, PDFs, audio and video by their first bytes. Drives without
// Unix permissions (exFAT, NTFS) mark every file as a program, and these are none.
func looksDocument(head []byte) bool {
	for _, m := range []string{
		"\x89PNG\r\n\x1a\n", "\xff\xd8\xff", "GIF87a", "GIF89a", "%PDF-", "OggS", "fLaC", "ID3",
		"\x1a\x45\xdf\xa3", // Matroska, WebM
	} {
		if bytes.HasPrefix(head, []byte(m)) {
			return true
		}
	}
	if len(head) < 12 {
		return false
	}
	kind := string(head[8:12])
	return string(head[4:8]) == "ftyp" || // MP4, MOV, HEIC, AVIF
		string(head[:4]) == "RIFF" && (kind == "WEBP" || kind == "WAVE" || kind == "AVI ")
}

// openTarget is a file or folder that passed every check, with links resolved.
type openTarget struct {
	path string
	dir  bool
}

func openFileErr(format string, args ...any) error {
	return fmt.Errorf("tools: open_file: "+format, args...)
}

// resolveOpenPath turns the argument into the real path of something that is there and safe to open.
func (r *Registry) resolveOpenPath(raw string) (openTarget, error) {
	p := raw
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home := os.UserHomeDir
		if f := r.deps.Exec.HomeDir; f != nil {
			home = f
		}
		h, err := home()
		if err != nil {
			return openTarget{}, openFileErr("cannot find the home directory: %w", err)
		}
		p = filepath.Join(h, rest)
	}
	if err := checkOpenPath(p); err != nil {
		return openTarget{}, err
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if errors.Is(err, os.ErrNotExist) {
		return openTarget{}, openFileErr("there is no file or folder %q", p)
	}
	if err != nil {
		return openTarget{}, openFileErr("%w", err)
	}
	return checkOpenTarget(real)
}

// checkOpenPath accepts an absolute path of plain characters. Being absolute, it can't start with
// a dash or a URL scheme; a line break could still make xdg-open read a later line as a URL, and
// a direction override could show the user another name than the one that opens.
func checkOpenPath(p string) error {
	switch {
	case strings.TrimSpace(p) == "":
		return openFileErr(`"path" must not be empty`)
	case len(p) > maxOpenPath:
		return openFileErr("the path is longer than %d bytes", maxOpenPath)
	case !utf8.ValidString(p):
		return openFileErr("the path is not valid text")
	}
	for _, c := range p {
		if unicode.IsControl(c) || unicode.In(c, unicode.Zl, unicode.Zp) || c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069 {
			return openFileErr("the path has control characters")
		}
	}
	if !filepath.IsAbs(p) {
		return openFileErr("%q is not an absolute path; start it with ~/ or give the whole path", p)
	}
	return platformOpenPath(p)
}

// checkOpenTarget checks a path without links in it. It runs when the call is prepared and again
// right before opening, since the file may have been replaced meanwhile.
func checkOpenTarget(p string) (openTarget, error) {
	if err := checkOpenPath(p); err != nil { // a link can lead to a name the argument couldn't have
		return openTarget{}, err
	}
	refuse := func(why string) (openTarget, error) {
		return openTarget{}, openFileErr("%s %s; only documents and folders can be opened", p, why)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return openTarget{}, openFileErr("%w", err)
	}
	if fi.IsDir() {
		if bundleExt[lowerExt(p)] {
			return refuse("is an app or an installer")
		}
		if in, err := os.Stat(filepath.Join(p, "Contents", "MacOS")); err == nil && in.IsDir() {
			return refuse("is an app")
		}
		return openTarget{path: p, dir: true}, nil
	}
	if !fi.Mode().IsRegular() {
		return refuse("is not a regular file")
	}
	if ext := lowerExt(p); runExt[ext] || platformRunExt(ext) {
		return refuse("is a program, script, shortcut or installer")
	}
	// Not blocking, in case a pipe took the file's place just now.
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return openTarget{}, openFileErr("%w", err)
	}
	defer f.Close()
	if fi, err = f.Stat(); err != nil {
		return openTarget{}, openFileErr("%w", err)
	}
	if !fi.Mode().IsRegular() {
		return refuse("is not a regular file")
	}
	head := make([]byte, sniffLen)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return openTarget{}, openFileErr("%w", err)
	}
	if looksRunnable(head[:n]) {
		return refuse("is a program or a script")
	}
	if executable(fi) && !looksDocument(head[:n]) {
		return refuse("is marked as a program")
	}
	return openTarget{path: p}, nil
}

func openFileDef() *toolDef {
	return &toolDef{
		name: "open_file",
		desc: "Open a local document, picture or folder in its default app. Programs, scripts, shortcuts and installers are refused. " +
			"Use windows or a screenshot afterwards to see it.",
		args: append([]argSpec{
			{name: "path", typ: "string", required: true, desc: "Absolute path of the file or folder, or one starting with ~/"},
		}, metaArgs()...),
		mutates: true,
		prepare: func(r *Registry, _ context.Context, args map[string]any) (Prepared, error) {
			target, err := r.resolveOpenPath(argStr(args, "path"))
			if err != nil {
				return Prepared{}, err
			}
			label := argStr(args, "label")
			if label == "" {
				label = filepath.Base(target.path)
			}
			gen := r.generation()
			step := core.Step{Tool: "open_file", Title: fmt.Sprintf("Opening “%s”", label), Detail: "open " + target.path, Note: agentNote(args)}
			return Prepared{Step: step, Run: func(ctx context.Context) (mcp.CallResult, error) {
				if err := ctx.Err(); err != nil {
					return mcp.CallResult{}, err
				}
				if err := r.verifyTarget(ctx, ground{gen: gen}); err != nil {
					return mcp.CallResult{}, err
				}
				// A folder on the way may be a link by now, or the file another one.
				real, err := filepath.EvalSymlinks(target.path)
				if err != nil {
					return mcp.CallResult{}, openFileErr("%w", err)
				}
				if real != target.path {
					return mcp.CallResult{}, openFileErr("%s now leads to %s; nothing was opened", target.path, real)
				}
				now, err := checkOpenTarget(real)
				if err != nil {
					return mcp.CallResult{}, err
				}
				if now != target {
					return mcp.CallResult{}, openFileErr("%s was replaced; nothing was opened", target.path)
				}
				// The disk may be slow: a takeover or reset during the checks must still stop it.
				if err := ctx.Err(); err != nil {
					return mcp.CallResult{}, err
				}
				if err := r.verifyTarget(ctx, ground{gen: gen}); err != nil {
					return mcp.CallResult{}, err
				}
				text, err := r.openTarget(ctx, target)
				if err != nil {
					return mcp.CallResult{}, err
				}
				return textResult(text), nil
			}}, nil
		},
	}
}
