//go:build darwin && cgo

package cocoa

/*
#include <stdlib.h>
#include "native.h"
#include "clipboard.h"
*/
import "C"

import "unsafe"

// CopyText replaces what is on the general pasteboard with text, as plain text and nothing else.
func CopyText(text string) error {
	// With its length, since a C string ends at a NUL. CString adds one, so it is never empty.
	s := C.CString(text)
	defer C.free(unsafe.Pointer(s))
	return failure("copy", C.fz_ui_copy(s, C.size_t(len(text))))
}
