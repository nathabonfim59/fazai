package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Any program of the user's can write settings.json, a command of the agent's too. So the two
// settings that keep the user in charge are also kept apart, as fazai last saved them. When the
// file has weaker ones, those don't count until the user agreed. This catches an edit, not a
// program that rewrites both files.

const agreedFile = "agreed-settings.json"

type agreedSettings struct {
	Approvals    core.ApprovalMode `json:"approvals"`
	NeedTakeover bool              `json:"need_takeover"`
}

// approvalOrder goes from the most questions to the fewest.
var approvalOrder = []core.ApprovalMode{core.ApproveEverything, core.ApproveConsequential, core.ApproveNothing, core.ApproveYolo}

func (s *Store) agreedPath() privatePath { return privatePath{base: s.stateDir, name: agreedFile} }

func (s *Store) saveAgreed(set core.Settings) error {
	data, err := json.Marshal(agreedSettings{set.Approvals, set.NeedTakeover})
	if err != nil {
		return err
	}
	return writePrivateFile(s.agreedPath(), "settings", append(data, '\n'))
}

// Guard compares found, just loaded, with what the user agreed to. It returns the settings to use,
// and whether found is weaker than those. Without a copy yet, found is taken as it is and the copy
// made: it is from a version that kept none, or from another computer.
func (s *Store) Guard(found core.Settings) (use core.Settings, weaker bool, err error) {
	data, err := readPrivateFile(s.agreedPath(), 1<<10)
	if errors.Is(err, fs.ErrNotExist) {
		return found, false, s.saveAgreed(found)
	}
	d := core.DefaultSettings()
	was := agreedSettings{d.Approvals, d.NeedTakeover}
	if err != nil || json.Unmarshal(data, &was) != nil || !slices.Contains(approvalOrder, was.Approvals) {
		was = agreedSettings{d.Approvals, d.NeedTakeover} // it can't be read: only the defaults are sure
	}
	use = found
	if slices.Index(approvalOrder, found.Approvals) > slices.Index(approvalOrder, was.Approvals) {
		use.Approvals, weaker = was.Approvals, true
	}
	if was.NeedTakeover && !found.NeedTakeover {
		use.NeedTakeover, weaker = true, true
	}
	if weaker {
		return use, true, nil
	}
	if err := s.saveAgreed(found); err != nil {
		return use, false, fmt.Errorf("config: %w", err)
	}
	return use, false, nil
}
