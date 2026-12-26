package plugin

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type entry struct {
	name string
	body string
	mode fs.FileMode
}

func zipBytes(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.body); err != nil && !strings.HasSuffix(e.name, "/") {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestHostileZip(t *testing.T) {
	m := entry{name: "plugin.json", body: manifestJSON("bad", "")}
	l := entry{name: "main.lua", body: "return 1"}
	for _, c := range []struct {
		name string
		add  []entry
		want string
	}{
		{"parent", []entry{{name: "../evil.lua"}}, "leads out"},
		{"inner parent", []entry{{name: "a/../../evil.lua"}}, "leads out"},
		{"absolute", []entry{{name: "/etc/passwd"}}, "full path"},
		{"backslash", []entry{{name: `..\evil.lua`}}, "isn't allowed"},
		{"drive", []entry{{name: `C:evil.lua`}}, "isn't allowed"},
		{"nul", []entry{{name: "a\x00b"}}, "isn't allowed"},
		{"stream", []entry{{name: "main.lua:x"}}, "isn't allowed"},
		{"symlink", []entry{{name: "link", body: "/etc", mode: fs.ModeSymlink | 0o777}}, "is a link"},
		{"device", []entry{{name: "dev", mode: fs.ModeDevice | 0o666}}, "isn't a plain file"},
		{"fifo", []entry{{name: "pipe", mode: fs.ModeNamedPipe | 0o666}}, "isn't a plain file"},
		{"duplicate", []entry{{name: "main.lua", body: "return 2"}}, "twice"},
		{"case", []entry{{name: "MAIN.lua", body: "return 2"}}, "upper case"},
		{"folder case", []entry{{name: "lib/a.lua"}, {name: "Lib/b.lua"}}, "upper case"},
		{"file and folder", []entry{{name: "x", body: "1"}, {name: "x/y", body: "1"}}, "both a file and a folder"},
		{"reserved", []entry{{name: "aux.lua"}}, "reserved on Windows"},
		{"reserved folder", []entry{{name: "lib/COM1/a"}}, "reserved on Windows"},
		{"trailing dot", []entry{{name: "a."}}, "ends with a dot"},
		{"accent", []entry{{name: "é.lua"}}, "isn't allowed"},
		{"deep", []entry{{name: strings.Repeat("a/", 20) + "b"}}, "too many folders"},
		{"bomb", []entry{{name: "big", body: strings.Repeat("\x00", 8<<20)}}, "zip bomb"},
		{"broken code", []entry{{name: "lib.lua", body: "local = 1"}}, "lib.lua:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			files, err := readZip(zipBytes(t, append([]entry{m, l}, c.add...)...))
			if err == nil {
				_, err = newBundle(files, false)
			}
			wantErr(t, err, c.want)
		})
	}
	t.Run("too many", func(t *testing.T) {
		var es []entry
		for i := range maxFiles + 1 {
			es = append(es, entry{name: "f" + strings.Repeat("x", i%50) + string(rune('a'+i%26)) + "/" + strings.Repeat("y", i/50+1)})
		}
		_, err := readZip(zipBytes(t, es...))
		wantErr(t, err, "more than 2000 files")
	})
	t.Run("lying size", func(t *testing.T) {
		// The header says 10 bytes; the data unpacks to 40 MB that don't compress much better
		// than the ratio allows. Only counting real bytes finds it.
		var packed bytes.Buffer
		fw, _ := flate.NewWriter(&packed, flate.BestCompression)
		block := []byte(strings.Repeat("abcdefgh\x00\x01", 100))
		for i := range 45000 {
			block[i%len(block)] ^= byte(i)
			fw.Write(block)
		}
		fw.Close()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.CreateRaw(&zip.FileHeader{Name: "big", Method: zip.Deflate, CompressedSize64: uint64(packed.Len()), UncompressedSize64: 10})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(packed.Bytes())
		zw.Close()
		if _, err := readZip(buf.Bytes()); err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("total", func(t *testing.T) {
		files := map[string][]byte{}
		for _, n := range []string{"a", "b", "c"} {
			files[n] = make([]byte, 30<<20)
		}
		wantErr(t, checkTree(files), "larger than 64 MB")
	})
}

func TestZipRoot(t *testing.T) {
	m, l := manifestJSON("ok", ""), "return 1"
	for name, es := range map[string][]entry{
		"root":   {{name: "plugin.json", body: m}, {name: "main.lua", body: l}},
		"folder": {{name: "ok-1.0/"}, {name: "ok-1.0/plugin.json", body: m}, {name: "ok-1.0/main.lua", body: l}, {name: "__MACOSX/ok-1.0/._main.lua", body: "x"}},
	} {
		files, err := readZip(zipBytes(t, es...))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := newBundle(files, false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	_, err := readZip(zipBytes(t, entry{name: "a/plugin.json", body: m}, entry{name: "b/main.lua", body: l}))
	wantErr(t, err, "no plugin.json")
}

func TestFolderWithLinksIsRefused(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "plugin.json"), manifestJSON("ok", ""))
	writeFile(t, filepath.Join(dir, "main.lua"), "return 1")
	outside := t.TempDir()
	writeFile(t, outside+"/a.txt", "private")
	at := filepath.Join(dir, "data")
	link(t, outside, at)
	_, err := readSource(dir)
	wantErr(t, err, "is a link")
	os.Remove(at)
	if runtime.GOOS == "windows" { // a junction is no link to Go, but it is one to people
		junction(t, outside, at)
		_, err := readSource(dir)
		wantErr(t, err, "is a link")
	}
}

func TestManifest(t *testing.T) {
	for _, c := range []struct{ json, want string }{
		{`{"id":"ok","name":"n","version":"1","api":1,"permissions":{"exec":["x"]}}`, "exec"},
		{`{"id":"ok","name":"n","version":"1","api":2,"permissions":{}}`, `"api" must be 1`},
		{`{"id":"Bad","name":"n","version":"1","api":1}`, "the id"},
		{`{"id":"con","name":"n","version":"1","api":1}`, "reserved"},
		{`{"id":"ok","name":"n","version":"1","api":1,"native":"browser"}`, "only for the plugins that come with fazai"},
		{`{"id":"ok","name":"a\u202eb","version":"1","api":1}`, "can't be shown"},
		{`{"id":"ok","name":"n","version":"1","api":1,"main":"../x.lua"}`, "leads out"},
		{"{\n\"id\": 3\n}", "line 2"},
		{`{"id":"ok","name":"n","version":"1","api":1} x`, "after the closing brace"},
	} {
		_, err := parseManifest([]byte(c.json), false)
		wantErr(t, err, c.want)
	}
	for kind, bad := range map[string][]string{
		"http": {"localhost", "http://example.com:80", "https://a.com", "10.0.0.1", "127.0.0.1", "*.com", "a.com/x", "u@a.com", "a.com:0",
			"http://localhost", "http://192.168.1.1:80", "127.1", "*", "[::1]", "foo.localhost", "169.254.169.254"},
		"commands": {"sh", "bash -c", "/usr/bin/ffmpeg", "../x", "python3.13 x.py", "sudo ls", "env", "xargs", "find", "node", "Bash", "busybox",
			"nohup x", "a  b", "bash.exe", "ssh host", "perl5.38"},
		"read":    {"~", "~/", "/", "~/../x", "relative", "/a/../b", "~/a/./b"},
		"write":   {"~", "/"},
		"secrets": {"A-B", "1A", "A B"},
		"tools":   {"Click", "a-b"},
	} {
		for _, s := range bad {
			p := Permissions{}
			switch kind {
			case "http":
				p.HTTP = []string{s}
			case "commands":
				p.Commands = []string{s}
			case "read":
				p.Read = []string{s}
			case "write":
				p.Write = []string{s}
			case "secrets":
				p.Secrets = []string{s}
			case "tools":
				p.Tools = []string{s}
			}
			if p.check() == nil {
				t.Errorf("%s %q accepted", kind, s)
			}
		}
	}
	good := Permissions{HTTP: []string{"api.example.com", "*.example.com", "a.com:8443", "http://localhost:3000", "http://127.0.0.1:1", "8.8.8.8"},
		Commands: []string{"ffmpeg -i", "ttb pane ls", "notify-send"}, Read: []string{"~/Pictures", "/mnt/x"}, Tools: []string{"*", "open_url"}, Secrets: []string{"A_1"}}
	if err := good.check(); err != nil {
		t.Error(err)
	}
}

func TestCovered(t *testing.T) {
	a := (&Permissions{HTTP: []string{"a.com"}, Write: []string{"~/x"}, Tools: []string{"*"}}).keys()
	for _, c := range []struct {
		p  Permissions
		ok bool
	}{
		{Permissions{}, true},
		{Permissions{HTTP: []string{"a.com"}, Read: []string{"~/x"}, Tools: []string{"click"}}, true},
		{Permissions{HTTP: []string{"b.com"}}, false},
		{Permissions{UI: true}, false},
		{Permissions{HTML: true}, false},
		{Permissions{Ask: true}, false},
		{Permissions{Write: []string{"~/y"}}, false},
	} {
		if covered(a, c.p.keys()) != c.ok {
			t.Errorf("%+v: want %v", c.p, c.ok)
		}
	}
}
