package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// A question about fazai itself is asked in every approval mode, needs no agent, and only a yes
// makes the change.
func TestAskChange(t *testing.T) {
	for name, tc := range map[string]struct {
		answer func(*Controller, string)
		want   error
		ran    bool
	}{
		"yes":       {func(c *Controller, id string) { c.Answer(id, true) }, nil, true},
		"no":        {func(c *Controller, id string) { c.Answer(id, false) }, tools.ErrNotAgreed, false},
		"no answer": {func(*Controller, string) {}, tools.ErrNoAnswer, false},
		"canceled":  {func(c *Controller, _ string) { c.Cancel() }, tools.ErrNoAnswer, false},
	} {
		t.Run(name, func(t *testing.T) {
			reg, err := tools.New(tools.Dependencies{})
			if err != nil {
				t.Fatal(err)
			}
			h := newHarness(t, withDeps(func(d *Dependencies) {
				d.Tools = reg
				if name == "no answer" {
					d.Timing.ApprovalTimeout = 30 * time.Millisecond
				}
			}), withSettings(func(s *core.Settings) { s.Approvals = core.ApproveYolo }))
			ran := false
			done := make(chan error, 1)
			ch := tools.Change{Title: "Changing it", Detail: "It would change.", Run: func(context.Context) error { ran = true; return nil }}
			if !h.c.AskChange(ch, func(err error) { done <- err }) {
				t.Fatal("not asked while idle")
			}
			if h.c.AskChange(ch, func(error) {}) {
				t.Error("asked while another question is open")
			}
			evs := h.until(func(e core.Event) bool { return e.Kind == core.EvApprovalRequested })
			a := evs[len(evs)-1].Approval
			if a.Detail != ch.Detail || !a.Prose {
				t.Errorf("approval %+v", a)
			}
			tc.answer(h.c, a.ID)
			select {
			case err := <-done:
				if !errors.Is(err, tc.want) || ran != tc.ran {
					t.Errorf("ended with %v, ran %v; want %v, %v", err, ran, tc.want, tc.ran)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("it never ended")
			}
			for end := time.Now().Add(5 * time.Second); h.c.Status().State.Busy(); time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("fazai stayed busy")
				}
			}
		})
	}
}
