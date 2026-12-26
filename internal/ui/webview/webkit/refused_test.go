package webkit

import (
	"os"
	"os/exec"
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// One open door turns pages off for good, so this runs in a process of its own.
func TestAnOpenDoor(t *testing.T) {
	if os.Getenv("FAZAI_TEST_REFUSED") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAnOpenDoor$", "-test.v")
		cmd.Env = append(os.Environ(), "FAZAI_TEST_REFUSED=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	other, r := newRig(t, nil), newRig(t, nil)
	other.arrive()
	w := r.last()
	w.ev.Navigate(page.URI, true)
	w.ev.Finished()
	w.ev.Message(`{"open":["RTCPeerConnection in a frame"],"done":true}`)
	if !w.closed || r.State() != page.Failed || page.Refused() == "" || len(r.messages) != 0 {
		t.Fatalf("closed %t, state %v, refused %q", w.closed, r.State(), page.Refused())
	}
	r.Load("<b>", "")
	r.drain()
	if len(r.webs) != 1 || r.State() != page.Failed {
		t.Error("another page is shown after it")
	}
	other.Load("<b>", "") // the one that was fine loads nothing new either
	other.drain()
	if !other.last().closed || other.State() != page.Failed {
		t.Error("an open page goes on to another")
	}
}
