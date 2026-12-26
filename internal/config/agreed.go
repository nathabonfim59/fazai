package config

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Any program of the user's can write settings.json, a command of the agent's too. So the settings
// that keep the user in charge are also kept apart, as fazai last saved them: when to ask, whether
// touching the mouse must be noticed, whether plugins may show web pages, and which agent and model
// get to see the screen. When the file has weaker ones, or another agent, those don't count until
// the user agreed. This catches an edit, not a program that rewrites both files. TestEverySetting…
// has the reason why each of the others may stay out.

const agreedFile = "agreed-settings.json"

type agreedSettings struct {
	Approvals    core.ApprovalMode `json:"approvals"`
	NeedTakeover bool              `json:"need_takeover"`
	AllowHTML    bool              `json:"allow_html"`
	Agent        core.AgentKind    `json:"agent"`
	Model        string            `json:"model"`
}

// agreedCopy is agreedFile. Asked keeps what the user has yet to answer: settings.json loses it with
// the next setting fazai saves.
type agreedCopy struct {
	agreedSettings
	Asked *askedSettings `json:"asked,omitempty"`
}

type askedSettings struct {
	agreedSettings
	NeverKept bool `json:"never_kept,omitempty"`
	Saved     bool `json:"saved,omitempty"` // fazai saved settings.json since, without these
}

func agreedOf(s core.Settings) agreedSettings {
	if s.Agent == "" {
		s.Agent = core.AgentClaude
	}
	return agreedSettings{s.Approvals, s.NeedTakeover, s.AllowHTML, s.Agent, s.Model}
}

// SameAgreed reports whether the settings that need the user's yes are the same in both.
func SameAgreed(a, b core.Settings) bool { return agreedOf(a) == agreedOf(b) }

// TakeAgreed returns to with those settings from from.
func TakeAgreed(to, from core.Settings) core.Settings {
	to.Approvals, to.NeedTakeover, to.AllowHTML = from.Approvals, from.NeedTakeover, from.AllowHTML
	to.Agent, to.Model = from.Agent, from.Model
	return to
}

// Doubt is why settings need the user's yes.
type Doubt uint8

const (
	NoDoubt   Doubt = iota
	Changed         // the file differs from what the user agreed to
	NeverKept       // there is no copy to compare with: an older version kept none, or it was deleted or damaged
)

// approvalOrder goes from the most questions to the fewest.
var approvalOrder = []core.ApprovalMode{core.ApproveEverything, core.ApproveConsequential, core.ApproveNothing, core.ApproveYolo}

func (s *Store) agreedPath() privatePath { return privatePath{base: s.stateDir, name: agreedFile} }

func (s *Store) writeAgreed(c agreedCopy) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writePrivateFile(s.agreedPath(), "settings", append(data, '\n'))
}

// readAgreed is the copy, or false when there is none that makes sense.
func (s *Store) readAgreed() (c agreedCopy, ok bool) {
	data, err := readPrivateFile(s.agreedPath(), 16<<10)
	if err != nil || json.Unmarshal(data, &c) != nil || !slices.Contains(approvalOrder, c.Approvals) {
		return agreedCopy{}, false
	}
	c.agreedSettings = agreedOf(c.on(core.Settings{}))
	if c.Asked != nil && !slices.Contains(approvalOrder, c.Asked.Approvals) {
		c.Asked = nil
	}
	return c, true
}

func (a agreedSettings) on(s core.Settings) core.Settings {
	s.Approvals, s.NeedTakeover, s.AllowHTML, s.Agent, s.Model = a.Approvals, a.NeedTakeover, a.AllowHTML, a.Agent, a.Model
	return s
}

// saveAgreed records what the user chose in fazai. What they still have to answer stays, except
// where they chose something else now.
func (s *Store) saveAgreed(set core.Settings) error {
	now := agreedOf(set)
	was, ok := s.readAgreed()
	if ok && was.Asked != nil {
		a := was.Asked
		a.Saved = true
		if now.Approvals != was.Approvals {
			a.Approvals = now.Approvals
		}
		if now.NeedTakeover != was.NeedTakeover {
			a.NeedTakeover = now.NeedTakeover
		}
		if now.AllowHTML != was.AllowHTML {
			a.AllowHTML = now.AllowHTML
		}
		if now.Agent != was.Agent || now.Model != was.Model {
			a.Agent, a.Model = now.Agent, now.Model
		}
		if a.agreedSettings == now {
			was.Asked = nil
		}
	}
	return s.writeAgreed(agreedCopy{now, was.Asked})
}

// ForgetAsked drops what the user was asked about, after a no.
func (s *Store) ForgetAsked() error {
	s.agreedMu.Lock()
	defer s.agreedMu.Unlock()
	c, ok := s.readAgreed()
	if !ok || c.Asked == nil {
		return nil
	}
	c.Asked = nil
	return s.writeAgreed(c)
}

// Guard compares found, just loaded, with what the user agreed to. It returns the settings to use,
// and, with a doubt, wants: found with what the user has to say yes to. That stays in the copy until
// they answer. Without a copy that can be read, the defaults take the place of what keeps the user in
// charge. The agent and the model are then taken as they are: any other would send the screen to
// somebody the user didn't choose.
func (s *Store) Guard(found core.Settings) (use, wants core.Settings, doubt Doubt, err error) {
	s.agreedMu.Lock()
	defer s.agreedMu.Unlock()
	was, ok := s.readAgreed()
	why := Changed
	if !ok {
		why = NeverKept
		was.agreedSettings = agreedOf(core.DefaultSettings())
		was.Agent, was.Model = agreedOf(found).Agent, found.Model
	}
	if a := was.Asked; a != nil {
		if a.Saved && agreedOf(found) == was.agreedSettings {
			found = a.on(found)
		}
		if a.NeverKept && agreedOf(found) == a.agreedSettings {
			why = NeverKept
		}
	}
	use = found
	if slices.Index(approvalOrder, found.Approvals) > slices.Index(approvalOrder, was.Approvals) {
		use.Approvals, doubt = was.Approvals, why
	}
	if was.NeedTakeover && !found.NeedTakeover {
		use.NeedTakeover, doubt = true, why
	}
	if found.AllowHTML && !was.AllowHTML {
		use.AllowHTML, doubt = false, why
	}
	// A model belongs to its agent, so the two go together.
	if now := agreedOf(found); now.Agent != was.Agent || now.Model != was.Model {
		use.Agent, use.Model, doubt = was.Agent, was.Model, why
	}
	c := agreedCopy{agreedSettings: agreedOf(found)}
	if doubt != NoDoubt {
		c = agreedCopy{was.agreedSettings, &askedSettings{agreedSettings: agreedOf(found), NeverKept: doubt == NeverKept, Saved: was.Asked != nil && was.Asked.Saved}}
	}
	if err := s.writeAgreed(c); err != nil {
		return use, found, doubt, fmt.Errorf("config: %w", err)
	}
	return use, found, doubt, nil
}
