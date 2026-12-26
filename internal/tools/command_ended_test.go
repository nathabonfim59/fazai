package tools

import (
	"strings"
	"testing"
	"time"
)

func TestCommandResultNamesWhatItEnded(t *testing.T) {
	res := commandResult(CmdResult{Ended: []string{"firefox", "sleep"}}, false, time.Second, "")
	if txt := resText(t, res); res.IsError || !strings.Contains(txt, "ended with it: firefox, sleep.") || !strings.Contains(txt, "launch_app, open_url or open_file") {
		t.Errorf("error %t, %q", res.IsError, txt)
	}
	if txt := resText(t, commandResult(CmdResult{}, false, time.Second, "")); strings.Contains(txt, "launch_app") {
		t.Errorf("nothing was ended: %q", txt)
	}
}
