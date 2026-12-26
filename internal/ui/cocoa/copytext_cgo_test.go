//go:build darwin && cgo

package cocoa

import "testing"

// Both are refused before the pasteboard is touched: a test must not replace what is on it.
func TestCopyRefusesOtherThreadsAndBadText(t *testing.T) {
	if err := CopyText("words"); err == nil {
		t.Error("the pasteboard was written off the main thread")
	}
	onMain(func() {
		if err := CopyText("\xff\xfe"); err == nil {
			t.Error("bytes that are no text were copied")
		}
	})
}
