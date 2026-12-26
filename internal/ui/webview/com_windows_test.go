package webview

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// What WebView2 does with fazai's objects, done through their tables without it.

func TestCOMStream(t *testing.T) {
	ended := 0
	s := newStream(strings.NewReader("0123456789"), 10, func() { ended++ })
	read := func(n int) (string, uint32) {
		b, got := make([]byte, n), uint32(99)
		if err := s.do(3, uintptr(unsafe.Pointer(&b[0])), uintptr(n), uintptr(unsafe.Pointer(&got))); err != nil {
			t.Fatal(err)
		}
		return string(b[:got]), got
	}
	if a, _ := read(4); a != "0123" {
		t.Errorf("first read %q", a)
	}
	if b, n := read(100); b != "456789" || n != 6 {
		t.Errorf("the rest %q", b)
	}
	if _, n := read(1); n != 0 {
		t.Errorf("%d bytes after the end", n)
	}
	var now uint64
	if err := s.do(5, 3, io.SeekStart, uintptr(unsafe.Pointer(&now))); err != nil || now != 3 {
		t.Errorf("seek: %v, at %d", err, now)
	}
	var st statStg
	if err := s.do(12, uintptr(unsafe.Pointer(&st)), 1); err != nil || st.size != 10 || unsafe.Sizeof(st) != 80 {
		t.Errorf("stat: %v, %+v", err, st)
	}
	if err := s.do(4, 0, 0, 0); err == nil {
		t.Error("it was written to")
	}
	other, err := s.as(&iidStream)
	if err != nil {
		t.Fatal(err)
	}
	s.release()
	if ended != 0 {
		t.Error("it ended with a reader")
	}
	other.release()
	if ended != 1 || len(streams) != 0 {
		t.Errorf("ended %d times, %d left", ended, len(streams))
	}
}

func TestCOMHandler(t *testing.T) {
	var got []uintptr
	h := newHandler(iidNavigationStartingHandler, func(a, b uintptr) { got = append(got, a, b) })
	if err := h.do(3, 7, 8); err != nil || len(got) != 2 || got[0] != 7 || got[1] != 8 {
		t.Errorf("called with %v: %v", got, err)
	}
	if o, err := h.as(&iidStream); err == nil || o != 0 {
		t.Error("a handler is a stream")
	}
	same, err := h.as(&iidNavigationStartingHandler)
	if err != nil {
		t.Fatal(err)
	}
	h.release()
	if len(handlers) != 1 {
		t.Error("it went with a reference left")
	}
	if same.release(); len(handlers) != 0 {
		t.Error("it stayed")
	}
}

// The arguments and the scheme are what the browser is held in with.
func TestCOMSettings(t *testing.T) {
	o := object(unsafe.Pointer(settings()))
	args, err := o.text(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`--proxy-server="http://127.0.0.1:1"`, `--proxy-bypass-list="<-loopback>"`, `--host-resolver-rules="MAP * ~NOTFOUND"`} {
		if !strings.Contains(args, want) {
			t.Errorf("no %s", want)
		}
	}
	for _, iid := range settingsFaces {
		if f, err := o.as(iid); err != nil || f == 0 {
			t.Errorf("no interface %v: %v", iid, err)
		}
	}
	own, err := o.as(&iidEnvironmentOptions2)
	if err != nil {
		t.Fatal(err)
	}
	if on, err := own.int32(3); err != nil || on != 1 {
		t.Errorf("the folder is shared: %d, %v", on, err)
	}
	schemes, err := o.as(&iidEnvironmentOptions4)
	if err != nil {
		t.Fatal(err)
	}
	var n uint32
	var list uintptr
	if err := schemes.do(3, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&list))); err != nil || n != 1 {
		t.Fatalf("%d schemes: %v", n, err)
	}
	defer windows.CoTaskMemFree(at(list))
	if name, err := object(*(*uintptr)(at(list))).text(3, nil); err != nil || name != page.Scheme {
		t.Errorf("scheme %q, %v", name, err)
	}
}

func TestStatusRefusesOverrides(t *testing.T) {
	for _, name := range overrides {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "--proxy-server=example.org")
			if s := Status(); !strings.Contains(s, name) {
				t.Errorf("status %q", s)
			}
			if err := Load(); err == nil {
				t.Error("it loaded")
			}
		})
	}
}

func TestSweepLeavesWhatIsInUse(t *testing.T) {
	t.Setenv("TMP", t.TempDir())
	t.Setenv("TEMP", os.Getenv("TMP"))
	mine, err := newFolder()
	if err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(os.TempDir(), folderName+strconv.Itoa(1<<30)+"-1")
	other := filepath.Join(os.TempDir(), folderName+"notes")
	for _, d := range []string{dead, other} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	for d, want := range map[string]bool{mine: true, dead: false, other: true} {
		if _, err := os.Stat(d); (err == nil) != want {
			t.Errorf("%s is there: %t", filepath.Base(d), err == nil)
		}
	}
}
