package macsys

import "testing"

func TestHasEnv(t *testing.T) {
	reply := func(argc byte, rest string) []byte { return append([]byte{argc, 0, 0, 0}, rest...) }
	in := reply(2, "/bin/sh\x00\x00\x00sh\x00M=arg\x00A=1\x00M=env\x00\x00")
	for kv, want := range map[string]bool{"M=env": true, "A=1": true, "M=arg": false, "M=en": false, "sh": false, "": false} {
		if got := hasEnv(in, kv); got != want {
			t.Errorf("%q: %t", kv, got)
		}
	}
	for _, b := range [][]byte{nil, {1, 0}, reply(1, "no end"), {255, 255, 255, 255, 'x', 0, 'M', 0}} {
		if hasEnv(b, "M") {
			t.Errorf("found in %q", b)
		}
	}
}
