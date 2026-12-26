package winhud

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/shortcut"
)

// The answer shortcuts over the panel's own hot keys. Their rules are loop_answer_test.go's.
func TestMacAnswerShortcuts(t *testing.T) {
	m := newFakeMac()
	h := newHUD(m, Options{})
	hand := &fakeHands{}
	h.hands = func(func()) handWatch { return hand }
	r := startMacRig(t, m, h, newMacCtl())
	allow, deny := mustMacKey(shortcut.Allow), mustMacKey(shortcut.Deny)
	if r.press(allow, false) || r.press(deny, false) {
		t.Error("held with no question open")
	}
	r.ask("q1")
	byHand := func(k answerKey) { r.main(func() { hand.at[k] = time.Now() }) }

	// Another program's press, then fazai's own at the moment the user presses the same.
	if !r.press(allow, false) {
		t.Fatal("not held with a question open")
	}
	r.idle()
	time.Sleep(handSlack + 50*time.Millisecond)
	byHand(answerAllow)
	r.press(allow, true)
	r.idle()
	if got := r.ctl.answered(); len(got) != 0 {
		t.Fatalf("a press that isn't the user's answered %v", got)
	}
	err := r.h.Overlay().PassThrough(context.Background(), func() error {
		if r.press(allow, false) || r.press(deny, false) {
			t.Error("held during a guard")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.until("the shortcuts back", func() bool { return r.m.keys[deny] != nil })
	time.Sleep(answerDelay + 50*time.Millisecond)
	byHand(answerDeny)
	r.press(deny, false)
	r.until("the answer", func() bool { return len(r.ctl.answered()) > 0 })
	if got := r.ctl.answered(); !slices.Equal(got, []loopAnswer{{"q1", false}}) {
		t.Errorf("answered %v", got)
	}
}
