package winhud

import "github.com/nathabonfim59/fazai/internal/ui/copybook"

// answerHints are the shortcuts Deny and Allow name; the zero value names none. A button is as wide
// as its shortcut needs even while that is off: nothing on screen moves, and no page of a long
// question breaks elsewhere, when one stops working.
type answerHints struct {
	names [answerKeys]string
	off   [answerKeys]bool
}

// buttons are Deny and Allow for question id, in the order of the answer keys.
func (h answerHints) buttons(id string, m Measurer) [answerKeys]Button {
	var out [answerKeys]Button
	for k, text := range [answerKeys]copybook.Key{answerDeny: copybook.HUDDeny, answerAllow: copybook.HUDAllow} {
		plain := copybook.Text(text)
		label := plain
		if h.names[k] != "" {
			label += "  " + h.names[k]
		}
		b := newButton(Target{Action: answerBindings[k].action, ApprovalID: id}, label, answerKey(k) == answerAllow, m)
		if h.off[k] {
			b.Label.S, b.Label.Box.W = plain, m.Advance(plain, FontLabel)
		}
		out[k] = *b
	}
	return out
}
