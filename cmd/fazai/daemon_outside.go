package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/config"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/plugin"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// askRetry is how long a question about a changed file waits for fazai to be idle again.
const askRetry = time.Second

// guardSettings returns the settings to start with, and what to ask when settings.json is weaker
// than what the user is known to have agreed to (config.Store.Guard). found has what a yes gives.
func guardSettings(store *config.Store, loaded core.Settings) (use, found core.Settings, ask *plugin.Outside, err error) {
	use, found, doubt, err := store.Guard(loaded)
	if err != nil || doubt == config.NoDoubt {
		return use, found, nil, err
	}
	var lines []string
	if found.Approvals != use.Approvals {
		lines = append(lines, map[core.ApprovalMode]string{
			core.ApproveYolo:          "Yolo mode: every step runs without asking you, shell commands included.",
			core.ApproveNothing:       "Ask before: nothing. Only shell commands still ask.",
			core.ApproveConsequential: "Ask before: important steps, instead of every change.",
		}[found.Approvals])
	}
	if found.NeedTakeover != use.NeedTakeover {
		lines = append(lines, "Require takeover detection: off. fazai then also acts when it can't see that you touch the mouse or keyboard.")
	}
	if found.AllowHTML != use.AllowHTML {
		lines = append(lines, "HTML pages: plugins and the agent may show pages of their own.")
	}
	if found.Agent != use.Agent || found.Model != use.Model {
		model := "its usual model"
		if found.Model != "" {
			model = fmt.Sprintf("the model %q", found.Model)
		}
		lines = append(lines, fmt.Sprintf("Agent: %s with %s. It gets what you ask and pictures of your screen.", copybook.Text(copybook.AgentName(found.Agent)), model))
	}
	list := "\n• " + strings.Join(lines, "\n• ")
	ch := tools.Change{Title: "Taking over changed settings",
		Detail: "The file settings.json was changed, and not by fazai. If that wasn't you, say no. It would set this:" + list}
	if doubt == config.NeverKept {
		ch = tools.Change{Title: "Keeping your settings",
			Detail: "fazai now keeps its own copy of the settings that keep you in charge, and has none yet. In settings.json you had chosen this:" + list +
				"\nKeep it? If you didn't choose it, say no: then fazai's defaults count."}
	}
	return use, found, &plugin.Outside{Change: ch}, nil
}

// settingsChange gives the question of guardSettings what its answers do. Settings changed since
// win over the file.
func settingsChange(ctl core.Controller, store *config.Store, o plugin.Outside, found, use core.Settings) plugin.Outside {
	save := func(set core.Settings) error {
		now := ctl.Settings()
		if !config.SameAgreed(now, use) {
			return errors.New("the settings were changed meanwhile")
		}
		return ctl.UpdateSettings(config.TakeAgreed(now, set))
	}
	o.Run = func(context.Context) error {
		if found.Approvals != core.ApproveYolo {
			return save(found)
		}
		// Yolo can't come on while a request runs, and this question is one.
		without := found
		without.Approvals = use.Approvals
		if err := save(without); err != nil {
			return err
		}
		yoloLater(ctl)
		return nil
	}
	o.Drop = func() error {
		if err := store.ForgetAsked(); err != nil {
			return err
		}
		return ctl.UpdateSettings(ctl.Settings()) // settings.json may still have the others
	}
	return o
}

// asker is the controller's part in askOutside.
type asker interface {
	AskChange(ch tools.Change, done func(error)) bool
}

// askOutside asks about a changed file as soon as fazai is idle. Without an answer the change
// stays without effect, and fazai asks again at its next start.
func askOutside(ctx context.Context, ctl asker, o plugin.Outside, every time.Duration) {
	answer := make(chan error, 1)
	for !ctl.AskChange(o.Change, func(err error) { answer <- err }) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
	select {
	case <-ctx.Done():
	case err := <-answer:
		if errors.Is(err, tools.ErrNotAgreed) {
			err = o.Drop()
		}
		if err != nil && !errors.Is(err, tools.ErrNoAnswer) {
			slog.Error("a changed file", "err", err)
		}
	}
}
