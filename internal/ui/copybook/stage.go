package copybook

import "fmt"

// Copy of plugin views. What a view says itself comes from its plugin and is shown as written.
const (
	StageEmpty    Key = "Nothing to show"
	StageClose    Key = "Close"
	StagePrevious Key = "Previous"
	StageNext     Key = "Next"
	StageLoading  Key = "Opening the image…"

	// In place of an image that can't be shown.
	StageImageMissing     Key = "This image isn't there"
	StageImageUnreadable  Key = "fazai can't read this image"
	StageImageUnsupported Key = "This isn't a PNG, JPEG, WebP, GIF or SVG image"
	StageImageTooLarge    Key = "This image is too large to show"
	StageImageBroken      Key = "This image is damaged"
	StageImageWebP        Key = "Install webp-pixbuf-loader to see WebP images"
	StageImageSVG         Key = "Install librsvg to see SVG images"
	StageImageFormat      Key = "This system can't open images of this kind"

	// In place of a plugin's own page, or over it.
	StagePageHung    Key = "This page isn't answering. Esc closes it."
	StagePageFailed  Key = "This page stopped working"
	StagePageFlooded Key = "This page was stopped because it sent too much"
)

const stagePosition = "%d of %d"

// StagePosition is which slide is shown, e.g. "2 of 12".
func StagePosition(i, n int) string { return fmt.Sprintf(stagePosition, i, n) }
