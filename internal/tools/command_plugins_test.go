package tools

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCommandsAboutPluginsAlwaysAsk(t *testing.T) {
	r, err := New(Dependencies{Exec: Exec{Dir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]bool{
		"fazai plugin install --yes x.zip":                 true,
		"/usr/bin/fazai  plugin folder gallery add /srv/x": true,
		`f"az"ai pl'ugi'n on x`:                            true,
		"cp x ~/.local/state/fazai/plugins/plugins.json":   true,
		"echo hello":              false,
		"fazai ctl status":        false,
		"npm install some-plugin": false,
	} {
		args, _ := json.Marshal(map[string]string{"command": line})
		p, err := r.Prepare(context.Background(), "run_command", args)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if p.AlwaysAsk != want || !p.MandatoryApproval {
			t.Errorf("%s: AlwaysAsk = %v, want %v", line, p.AlwaysAsk, want)
		}
	}
}
