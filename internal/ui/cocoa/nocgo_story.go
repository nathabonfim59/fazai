//go:build darwin && !cgo

package cocoa

func (*Form) WriteStory(int, int, int, string, []StoryRun) error { return ErrUnavailable }
func (*Form) StoryCaret(int) int                                 { return 0 }
func (*Form) StoryAtEnd(int) bool                                { return false }
func (*Form) ScrollStory(int, bool)                              {}
