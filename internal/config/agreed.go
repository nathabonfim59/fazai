package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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

// approvalOrder goes from the most questions to the fewest.
var approvalOrder = []core.ApprovalMode{core.ApproveEverything, core.ApproveConsequential, core.ApproveNothing, core.ApproveYolo}

func (s *Store) agreedPath() privatePath { return privatePath{base: s.stateDir, name: agreedFile} }

func (s *Store) saveAgreed(set core.Settings) error {
	data, err := json.Marshal(agreedOf(set))
	if err != nil {
		return err
	}
	return writePrivateFile(s.agreedPath(), "settings", append(data, '\n'))
}

// Guard compares found, just loaded, with what the user agreed to. It returns the settings to use,
// and whether found has something they didn't. Without a copy yet, found is taken as it is and the copy
// made: it is from a version that kept none, or from another computer.
func (s *Store) Guard(found core.Settings) (use core.Settings, weaker bool, err error) {
	data, err := readPrivateFile(s.agreedPath(), 1<<10)
	if errors.Is(err, fs.ErrNotExist) {
		return found, false, s.saveAgreed(found)
	}
	safe := agreedOf(core.DefaultSettings())
	was := safe
	if err != nil || json.Unmarshal(data, &was) != nil || !slices.Contains(approvalOrder, was.Approvals) {
		was = safe // it can't be read: only the defaults are sure
	}
	use = found
	if slices.Index(approvalOrder, found.Approvals) > slices.Index(approvalOrder, was.Approvals) {
		use.Approvals, weaker = was.Approvals, true
	}
	if was.NeedTakeover && !found.NeedTakeover {
		use.NeedTakeover, weaker = true, true
	}
	if found.AllowHTML && !was.AllowHTML {
		use.AllowHTML, weaker = false, true
	}
	// A model belongs to its agent, so the two go together.
	if now := agreedOf(found); now.Agent != was.Agent || now.Model != was.Model {
		use.Agent, use.Model, weaker = was.Agent, was.Model, true
	}
	if weaker {
		return use, true, nil
	}
	if err := s.saveAgreed(found); err != nil {
		return use, false, fmt.Errorf("config: %w", err)
	}
	return use, false, nil
}
