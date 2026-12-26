//go:build unix

package tools

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenFileLinksAndModes(t *testing.T) {
	dir := realTemp(t)
	link := func(target, name string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	doc := put(t, filepath.Join(dir, "doc.txt"), "hello", 0o644)
	c := newConvDeps(t)
	p := c.prepare(t, "open_file", pathArgs(t, link(doc, "link.png")))
	if p.Step.Detail != "open "+doc {
		t.Fatalf("the step hides where the link leads: %+v", p.Step)
	}
	if _, err := p.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantArgv(t, c.cmds.Calls()[0], openerArgv(doc, false)...)

	c = newConvDeps(t)
	c.prepareErr(t, "open_file", pathArgs(t, link(put(t, filepath.Join(dir, "x.sh"), "id", 0o644), "nice.txt")))
	c.prepareErr(t, "open_file", pathArgs(t, put(t, filepath.Join(dir, "tool.txt"), "id", 0o755)))
	// A link to a name the argument could not have had.
	c.prepareErr(t, "open_file", pathArgs(t, link(put(t, filepath.Join(dir, "a\nhttp:x"), "id", 0o644), "line.txt")))
	fifo := filepath.Join(dir, "pipe.txt")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	c.prepareErr(t, "open_file", pathArgs(t, fifo)) // and doesn't hang

	// The file, or a folder on its way, became a link after the check.
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	p = c.prepare(t, "open_file", pathArgs(t, put(t, filepath.Join(sub, "a.txt"), "x", 0o644)))
	if err := os.Rename(sub, sub+"2"); err != nil {
		t.Fatal(err)
	}
	link(sub+"2", "sub")
	if _, err := p.Run(context.Background()); err == nil || len(c.cmds.Calls()) != 0 {
		t.Fatalf("followed a new link: %v", err)
	}
	if err := os.Chmod(doc, 0o755); err != nil {
		t.Fatal(err)
	}
	c.prepareErr(t, "open_file", pathArgs(t, doc))
}
