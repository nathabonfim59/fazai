package tools

import (
	"path/filepath"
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
