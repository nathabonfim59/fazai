//go:build darwin

package cocoa

import "strings"

// The controls of a transcript, beside the other ones of a Form.
const (
	// ControlItems is a list with rows of two lines, which SetRows fills with ItemRow's. Beyond
	// Pick it reports Click, with on for a row pressed, or Return or Space on it, and without for
	// the Delete key on it.
	ControlItems ControlKind = iota + 20
	// ControlStory is a long text to read, select and copy from, which WriteStory fills. Pick is a
	// link in it pressed, with its place in the text.
	ControlStory
	// ControlNote is a ControlMessage the Tab key gets out of.
	ControlNote
)

// ItemRow is a row of ControlItems. spoken is all of it for assistive technology; off dims it.
func ItemRow(title, when, meta, spoken string, off bool) string {
	dim := ""
	if off {
		dim = "1"
	}
	fields := []string{title, when, meta, spoken, dim}
	for i, f := range fields {
		fields[i] = strings.ReplaceAll(f, itemSep, " ")
	}
	return strings.Join(fields, itemSep)
}

const itemSep = "\x1f"

// StoryInk is how a run of a story is written.
type StoryInk int

const (
	StoryBody StoryInk = iota
	StoryMuted
	StoryBold
	StoryMono
	StoryBad
	StoryWarn
	StoryLink
)

// colour is a run's own colour, none for the system's plain one.
func (i StoryInk) colour() (ink Ink, own bool) {
	switch i {
	case StoryMuted:
		return inkMuted, true
	case StoryBad:
		return inkBad, true
	case StoryWarn:
		return inkWarn, true
	case StoryLink:
		return inkLink, true
	}
	return Ink{}, false
}

// StoryRun is a stretch of a story's text. Its paragraph is Above points under the one before and
// In points in from the left.
type StoryRun struct {
	At, Len   int // UTF-16 units, from the start of the text written
	Ink       StoryInk
	Above, In float64
}
