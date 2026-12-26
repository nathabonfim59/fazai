//go:build darwin && cgo

package cocoa

/*
#include <stdlib.h>
#include "form.h"
#include "story.h"
*/
import "C"

import "unsafe"

// WriteStory puts text in place of the n UTF-16 units from at on. It moves neither what is in view
// nor the selection. runs cover the text, in order.
func (f *Form) WriteStory(id, at, n int, text string, runs []StoryRun) error {
	if f.ref == nil {
		return errFormClosed
	}
	s := C.CString(text)
	defer C.free(unsafe.Pointer(s))
	c := make([]C.fz_ui_run, len(runs)+1) // never empty
	for i, r := range runs {
		c[i] = C.fz_ui_run{at: C.int(r.At), len: C.int(r.Len), ink: C.int(r.Ink), above: C.double(r.Above), in: C.double(r.In)}
		if ink, own := r.Ink.colour(); own {
			c[i].own, c[i].colour = 1, C.fz_ui_pair{light: C.uint32_t(ink.Light), dark: C.uint32_t(ink.Dark)}
		}
	}
	return failure("write a text", C.fz_ui_story_write(f.ref, C.int(id), C.int(at), C.int(n), s, &c[0], C.int(len(runs))))
}

// StoryCaret is where a story's selection starts, in UTF-16 units.
func (f *Form) StoryCaret(id int) int {
	if f.ref == nil {
		return 0
	}
	return int(C.fz_ui_story_caret(f.ref, C.int(id)))
}

// StoryAtEnd reports whether a story's end is in view.
func (f *Form) StoryAtEnd(id int) bool {
	return f.ref != nil && C.fz_ui_story_at_end(f.ref, C.int(id)) != 0
}

// ScrollStory goes to a story's end, or else to its top, with nothing selected.
func (f *Form) ScrollStory(id int, end bool) {
	if f.ref != nil {
		C.fz_ui_story_scroll(f.ref, C.int(id), flag(end))
	}
}

// storyText is a story's text, its selection and how far it is scrolled, for tests.
func (f *Form) storyText(id int) (text string, from, to int, y float64) {
	var a, b C.int
	var cy C.double
	s := C.fz_ui_story_state(f.ref, C.int(id), &a, &b, &cy)
	defer C.free(unsafe.Pointer(s))
	return C.GoString(s), int(a), int(b), float64(cy)
}

// storySelect selects from a place to another and scrolls to y, for tests.
func (f *Form) storySelect(id, from, to int, y float64) {
	C.fz_ui_story_select(f.ref, C.int(id), C.int(from), C.int(to), C.double(y))
}
