package winhud

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The transcript in Windows' own rich text control: selectable, readable by screen readers, and
// quick with long texts. Text goes in as RTF, of which only escaped characters come from the
// conversation.

var (
	msftedit          = windows.NewLazySystemDLL("msftedit.dll")
	procGetDeviceCaps = gdi32.NewProc("GetDeviceCaps")
)

const (
	richEditClass   = "RICHEDIT50W"
	esNoOLEDragDrop = 0x0008
	wmLButtonDblClk = 0x0203
	smCxDrag        = 68
	smCyDrag        = 69

	emPosFromChar     = 0x00D6
	emCharFromPos     = 0x00D7
	emExGetSel        = 0x0434
	emExLimitText     = 0x0435
	emExSetSel        = 0x0437
	emSetBkgndColor   = 0x0443
	emSetCharFormat   = 0x0444
	emGetParaFormat   = 0x043D
	emSetEventMask    = 0x0445
	emSetParaFormat   = 0x0447
	emSetUndoLimit    = 0x0452
	emGetTextLengthEx = 0x045F
	emSetTextEx       = 0x0461
	emSetZoom         = 0x04E1
	emGetScrollPos    = 0x04DD
	emSetScrollPos    = 0x04DE

	enmSelChange = 0x00080000
	enSelChange  = 0x0702
	stSelection  = 2
	gtlNumChars  = 2 | 8 // precise
	cpUnicode    = 1200
	scfSelection = 1
	cfmLink      = 0x20
	logPixelsY   = 90
	sbTop        = 6
	rdwAll       = 0x1 | 0x4 | 0x400 // INVALIDATE, ERASE, FRAME
	sbBottom     = 7
)

// winStory is a conversations.Doc in a rich text control, on the settings thread.
type winStory struct {
	hwnd    uintptr
	skin    *skin
	line    int
	busy    bool // the selection is being moved for a change, and goes back
	pressed struct {
		point
		char int // -1 when nothing is, or the text there changed since
	}
}

type charRange struct{ from, to int32 }

func newWinStory(parent, id uintptr, on *skin) (*winStory, error) {
	if err := msftedit.Load(); err != nil {
		return nil, fmt.Errorf("winhud: load the text control: %w", err)
	}
	hwnd, err := createControl(wsExClientEdge, richEditClass, "",
		wsChild|wsTabStop|wsVScroll|esMultiline|esReadOnly|esNoOLEDragDrop, parent, id)
	if err != nil {
		return nil, err
	}
	sendMsg(hwnd, emSetUndoLimit, 0, 0)
	sendMsg(hwnd, emExLimitText, 0, 0x7FFFFFFE)
	sendMsg(hwnd, emSetEventMask, 0, enmSelChange)
	s := &winStory{hwnd: hwnd, skin: on}
	s.pressed.char = -1
	s.behind()
	on.scrolls(hwnd, func(pos int) {
		var at point
		sendMsg(hwnd, emGetScrollPos, 0, uintptr(unsafe.Pointer(&at)))
		at.y = int32(pos)
		sendMsg(hwnd, emSetScrollPos, 0, uintptr(unsafe.Pointer(&at)))
		runtime.KeepAlive(&at)
	})
	return s, nil
}

// behind gives the control the look's background: it asks nobody for one.
func (s *winStory) behind() {
	if s.skin.look == lookContrast {
		sendMsg(s.hwnd, emSetBkgndColor, 1, 0) // the system's own
		return
	}
	sendMsg(s.hwnd, emSetBkgndColor, 0, colorRef(s.skin.colors.field))
}

// setDPI scales the text to the window's monitor. The control works in the system's DPI.
func (s *winStory) setDPI(sc scale, line int) {
	s.line = line
	dc, _ := call(procGetDC, s.hwnd)
	base, _ := call(procGetDeviceCaps, dc, logPixelsY)
	call(procReleaseDC, s.hwnd, dc)
	num, den := uintptr(sc.dpi), base
	if num == den || den == 0 {
		num, den = 0, 0 // as it is
	}
	s.still(func() (int, int, int) { sendMsg(s.hwnd, emSetZoom, num, den); return 0, 0, 0 })
}

func (s *winStory) length() int {
	q := struct{ flags, codepage uint32 }{gtlNumChars, cpUnicode}
	n := sendMsg(s.hwnd, emGetTextLengthEx, uintptr(unsafe.Pointer(&q)), 0)
	runtime.KeepAlive(&q)
	return int(int32(n))
}

func (s *winStory) selection() charRange {
	var r charRange
	sendMsg(s.hwnd, emExGetSel, 0, uintptr(unsafe.Pointer(&r)))
	runtime.KeepAlive(&r)
	return r
}

func (s *winStory) choose(from, to int) {
	r := charRange{int32(from), int32(to)}
	sendMsg(s.hwnd, emExSetSel, 0, uintptr(unsafe.Pointer(&r)))
	runtime.KeepAlive(&r)
}

// place is where a character is in the control, in pixels.
func (s *winStory) place(char int) point {
	var p point
	sendMsg(s.hwnd, emPosFromChar, uintptr(unsafe.Pointer(&p)), uintptr(char))
	runtime.KeepAlive(&p)
	return p
}

func (s *winStory) spot(char int) int { return int(s.place(char).y) }

// top is the first character in view.
func (s *winStory) top() int {
	p := point{4, 4}
	r := sendMsg(s.hwnd, emCharFromPos, 0, uintptr(unsafe.Pointer(&p)))
	runtime.KeepAlive(&p)
	return min(max(0, int(int32(r))), s.length()) // an empty one can say 1
}

// still runs edit, which reports that it put grew more units in place of the n at at, and leaves the
// view and the selection on the text they were on.
func (s *winStory) still(edit func() (at, n, grew int)) {
	was := s.busy
	s.busy = true
	defer func() { s.busy = was }()
	shown := styleOf(s.hwnd)&wsVisible != 0
	if shown {
		sendMsg(s.hwnd, wmSetRedraw, 0, 0) // turning it on again would show a hidden control
	}
	sel := s.selection()
	top := s.top()
	y := s.spot(top)
	var pos point
	sendMsg(s.hwnd, emGetScrollPos, 0, uintptr(unsafe.Pointer(&pos)))

	at, n, grew := edit()
	moved := func(c int) int {
		switch {
		case c >= at+n:
			return c + grew
		case c > at:
			return min(c, at+max(0, n+grew-1)) // still in it, not in what follows
		}
		return c
	}
	// The end of a selection doesn't move with what comes right after it.
	to := int(sel.to)
	if to > at || n > 0 {
		to = moved(to)
	}
	from := int(sel.from)
	if from > at || n > 0 {
		from = moved(from)
	}
	s.choose(from, to)
	if top > at || n > 0 {
		top = moved(top)
	}
	sendMsg(s.hwnd, emSetScrollPos, 0, uintptr(unsafe.Pointer(&pos)))
	runtime.KeepAlive(&pos)
	// The position above is of 16 bits on some versions, and the text over the view may have grown.
	// A line is up to half again as high as the font's, so each round leaves about half the way.
	for range 12 {
		off := s.spot(top) - y
		if s.line == 0 || (off < s.line && off > -s.line) {
			break
		}
		sendMsg(s.hwnd, emLineScroll, 0, uintptr(off/s.line))
	}
	if shown {
		sendMsg(s.hwnd, wmSetRedraw, 1, 0)
		call(procRedrawWindow, s.hwnd, 0, 0, rdwAll) // its edge too
	}
}

func (s *winStory) Replace(at, n int, paras []conversations.Para) int {
	wrote := 0
	if at <= s.pressed.char {
		s.pressed.char = -1 // what comes after it, as an answer still being written, leaves it be
	}
	s.still(func() (int, int, int) {
		before := s.length()
		// The paragraph after can take on the look of the last one put before it.
		var after paraFormat
		if at+n < before {
			after = s.format(at + n)
		}
		s.choose(at, at+n)
		how := struct{ flags, codepage uint32 }{flags: stSelection}
		text := storyRTF(paras, storyInks(s.skin))
		if len(paras) == 0 {
			text = []byte{0}
		}
		sendMsg(s.hwnd, emSetTextEx, uintptr(unsafe.Pointer(&how)), uintptr(unsafe.Pointer(&text[0])))
		runtime.KeepAlive(&how)
		runtime.KeepAlive(text)
		wrote = s.length() - before + n
		if at+n < before {
			s.choose(at+wrote, at+wrote)
			sendMsg(s.hwnd, emSetParaFormat, 0, uintptr(unsafe.Pointer(&after)))
			runtime.KeepAlive(&after)
		}
		s.links(at, paras)
		return at, n, wrote - n
	})
	return wrote
}

// paraFormat is PARAFORMAT2: its size and what counts, then the format.
type paraFormat struct {
	size, mask uint32
	rest       [180]byte
}

// format is the indents and spacing of the paragraph a character is in. It moves the selection.
func (s *winStory) format(char int) paraFormat {
	f := paraFormat{size: uint32(unsafe.Sizeof(paraFormat{}))}
	s.choose(char, char)
	sendMsg(s.hwnd, emGetParaFormat, 0, uintptr(unsafe.Pointer(&f)))
	runtime.KeepAlive(&f)
	f.mask = 0x40 | 4 | 2 | 1 // PFM_SPACEBEFORE, OFFSET, RIGHTINDENT, STARTINDENT
	return f
}

// links marks the runs that do something when pressed, for assistive technology and the pointer. The
// control draws these in a blue of its own, whatever colour they have, which can't be read on black:
// only the light look has the mark. Presses are found by place, so they work the same.
func (s *winStory) links(at int, paras []conversations.Para) {
	if s.skin.look != lookLight {
		return
	}
	for _, p := range paras {
		for _, r := range p.Runs {
			n := 0
			for _, c := range r.Text {
				n += utf16.RuneLen(c)
			}
			if r.Ink == conversations.InkLink {
				// CHARFORMAT2W: its size, what counts and the effects.
				var f [116]byte
				binary.LittleEndian.PutUint32(f[0:], uint32(len(f)))
				binary.LittleEndian.PutUint32(f[4:], cfmLink)
				binary.LittleEndian.PutUint32(f[8:], cfmLink)
				s.choose(at, at+n)
				sendMsg(s.hwnd, emSetCharFormat, scfSelection, uintptr(unsafe.Pointer(&f)))
				runtime.KeepAlive(&f)
			}
			at += n
		}
		at++
	}
}

func (s *winStory) AtEnd() bool {
	return s.spot(s.length()) < clientSize(s.hwnd).h
}

func (s *winStory) ToEnd() {
	sendMsg(s.hwnd, wmVScroll, sbBottom, 0)
	if off := s.spot(s.length()) + s.line - clientSize(s.hwnd).h; off > 0 && s.line > 0 {
		sendMsg(s.hwnd, emLineScroll, 0, uintptr((off+s.line-1)/s.line))
	}
}

func (s *winStory) ToTop() {
	s.choose(0, 0)
	sendMsg(s.hwnd, wmVScroll, sbTop, 0)
}

func (s *winStory) Caret() int { return int(s.selection().from) }

// press is the button going down at a place in the control.
func (s *winStory) press(lp uintptr) { s.pressed.point, s.pressed.char = pointIn(lp), s.at(lp) }

// pointIn is the place in a mouse message.
func pointIn(lp uintptr) point {
	return point{int32(int16(uint16(lp))), int32(int16(uint16(lp >> 16)))}
}

// at is the character under a place in the control, or -1 beside the text.
func (s *winStory) at(lp uintptr) int {
	p := pointIn(lp)
	c := int(int32(sendMsg(s.hwnd, emCharFromPos, 0, uintptr(unsafe.Pointer(&p)))))
	runtime.KeepAlive(&p)
	// The control answers with the nearest one, however far.
	if at := s.place(c); c < 0 || p.x < at.x-int32(s.line) || p.x > at.x+int32(s.line) || p.y < at.y || p.y >= at.y+int32(s.line) {
		return -1
	}
	return c
}

// storyInks are the colours of the transcript by conversations.Ink, or none in high contrast, where
// the control uses the user's own.
func storyInks(s *skin) []style.RGB {
	if s.look == lookContrast {
		return nil
	}
	c := s.colors
	inks := make([]style.RGB, conversations.InkCount)
	for i := range inks {
		inks[i] = c.fieldText
	}
	inks[conversations.InkMeta], inks[conversations.InkLink] = c.muted, c.link
	inks[conversations.InkBad], inks[conversations.InkWarn] = c.bad, c.warn
	return inks
}

// storyRTF writes paragraphs as an RTF document with a NUL after it.
func storyRTF(paras []conversations.Para, inks []style.RGB) []byte {
	var b strings.Builder
	b.WriteString(`{\rtf1\ansi\uc1\deff0{\fonttbl{\f0\fnil\fcharset0 Segoe UI;}{\f1\fmodern\fcharset0 Consolas;}}{\colortbl;`)
	for _, c := range inks {
		fmt.Fprintf(&b, `\red%d\green%d\blue%d;`, c.R, c.G, c.B)
	}
	b.WriteString("}\n")
	for _, p := range paras {
		const twips = 15 // to a logical pixel
		in := convGap
		if p.In {
			in += 20
		}
		fmt.Fprintf(&b, `\pard\sb%d\li%d\ri%d`, p.Above*twips, in*twips, convGap*twips)
		for _, r := range p.Runs {
			b.WriteString(`{\plain\f0`)
			switch r.Ink {
			case conversations.InkMono:
				b.WriteString(`\f1`)
			case conversations.InkStep:
				b.WriteString(`\b`)
			case conversations.InkLink:
				b.WriteString(`\ul`)
			}
			ink := 0 // the system's
			if int(r.Ink) < len(inks) {
				ink = int(r.Ink) + 1
			}
			fmt.Fprintf(&b, `\fs%d\cf%d `, 2*fontPointsBody, ink)
			rtfText(&b, r.Text)
			b.WriteByte('}')
		}
		b.WriteString("\\par\n")
	}
	b.WriteString("}\x00")
	return []byte(b.String())
}

// rtfText writes text so that none of it is read as RTF.
func rtfText(b *strings.Builder, s string) {
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString(`\tab `)
		case r == '\\' || r == '{' || r == '}':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r >= 0x20 && r < 0x7F:
			b.WriteRune(r)
		case r < 0x20 || r == 0x7F:
			// Made visible long before.
		default:
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(b, `\u%d?`, int16(u))
			}
		}
	}
}
