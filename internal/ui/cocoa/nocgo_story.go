//go:build darwin && !cgo

package cocoa

func (*Form) WriteStory(int, int, int, string, []StoryRun) error { return ErrUnavailable }
func (*Form) StoryAtEnd(int) bool                                { return false }
func (*Form) ScrollStory(int, bool)                              {}
