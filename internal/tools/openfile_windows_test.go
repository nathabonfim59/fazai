package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWinOpenFile(t *testing.T) {
	f := useFakeWinOS(t)
	w := newWinRig(t, false)
	dir := realTemp(t)
	doc := put(t, filepath.Join(dir, "a.txt"), "hello", 0o644)
	w.run(t, "open_file", pathArgs(t, doc))
	w.run(t, "open_file", pathArgs(t, dir))
	opens, _, _ := f.calls()
	if len(opens) != 2 || opens[0] != [2]string{doc, w.dir} || opens[1] != [2]string{dir + `\`, w.dir} {
		t.Fatalf("opens %q", opens)
	}
	for _, p := range []string{
		put(t, filepath.Join(dir, "noext"), "x", 0o644), `\\server\share\a.txt`, `\\?\` + doc, `\\.\C:\a.txt`, doc + ":stream", doc + ".", `C:a.txt`, `\a.txt`,
	} {
		w.prepareErr(t, "open_file", pathArgs(t, p))
	}
}

// A junction is no link to Go. The question names the real place, and one that leads elsewhere by
// then opens nothing.
func TestWinOpenFileThroughJunction(t *testing.T) {
	f := useFakeWinOS(t)
	w := newWinRig(t, false)
	dir := realTemp(t)
	for _, d := range []string{"real", "other"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	doc := put(t, filepath.Join(dir, "real", "a.txt"), "hello", 0o644)
	put(t, filepath.Join(dir, "other", "a.txt"), "other", 0o644)
	at := filepath.Join(dir, "j")
	junction := func(to string) {
		t.Helper()
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, filepath.Join(dir, to)).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	t.Cleanup(func() { os.Remove(at) })
	junction("real")
	p := w.prepare(t, "open_file", pathArgs(t, filepath.Join(at, "a.txt")))
	if !strings.Contains(p.Step.Detail, doc) {
		t.Errorf("the question says %q, want %s", p.Step.Detail, doc)
	}
	// What was asked about is opened, wherever the junction leads by now.
	os.Remove(at)
	junction("other")
	if _, err := p.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if opens, _, _ := f.calls(); len(opens) != 1 || opens[0][0] != doc {
		t.Errorf("opens %q", opens)
	}
	// A junction in the place of the folder itself.
	p = w.prepare(t, "open_file", pathArgs(t, doc))
	os.Remove(at)
	if err := os.Rename(filepath.Join(dir, "real"), filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	at = filepath.Join(dir, "real")
	junction("other")
	if _, err := p.Run(context.Background()); err == nil {
		t.Error("opened what a junction put in its place")
	}
}
