package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// build compiles a small Go program for goos and returns its bytes. Such a program has real import
// tables, and swapping a name in them gives the others these tests need.
func build(t *testing.T, goos, goarch, source string) []byte {
	t.Helper()
	dir := t.TempDir()
	src, out := filepath.Join(dir, "main.go"), filepath.Join(dir, "out")
	if err := os.WriteFile(src, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const quiet = `package main

func main() { println("hello") }
`

// swap writes a name over another one, which must be there and be as long at least.
func swap(t *testing.T, data []byte, from, to string) []byte {
	t.Helper()
	if len(to) > len(from) {
		t.Fatalf("%q is longer than %q", to, from)
	}
	if !bytes.Contains(data, []byte(from+"\x00")) {
		t.Fatalf("no %q in the program", from)
	}
	to += strings.Repeat("\x00", len(from)-len(to))
	return bytes.ReplaceAll(data, []byte(from+"\x00"), []byte(to+"\x00"))
}

// want checks for an error with part in it; "" is for no error.
func want(t *testing.T, what string, data []byte, part string) {
	t.Helper()
	err := check(data)
	if (err == nil) != (part == "") || (err != nil && !strings.Contains(err.Error(), part)) {
		t.Errorf("%s: %v, want %q", what, err, part)
	}
}

func TestWindows(t *testing.T) {
	exe := build(t, "windows", "amd64", quiet)
	want(t, "a quiet program", exe, "")
	for name, part := range map[string]string{
		"WS2_32.dll":   "can open connections: it uses WS2_32.dll",
		"winhttp.dll":  "can open connections",
		"msvcp140.dll": "which Windows doesn't include",
		"vcruntime140": "which Windows doesn't include",
		"libgcc_s.dll": "which Windows doesn't include",
	} {
		want(t, name, swap(t, exe, "kernel32.dll", name), part)
	}
	want(t, "a function for connections", swap(t, exe, "SetWaitableTimer", "connect"), "it imports connect")
}

func TestMacOS(t *testing.T) {
	arm := build(t, "darwin", "arm64", quiet)
	want(t, "a quiet program", arm, "")
	want(t, "a library of somebody else", swap(t, arm, "/usr/lib/libSystem.B.dylib", "/opt/lib/libother.dylib"), "which macOS doesn't include")
	want(t, "a framework for the network", swap(t, arm, "/usr/lib/libSystem.B.dylib", "/System/Library/X/Network"), "can open connections: it uses")
	const long = "_pthread_cond_timedwait_relative_np"
	want(t, "a function of 14.2", swap(t, arm, long, "_AudioHardwareDestroyProcessTap"), "before macOS 14.2")
	want(t, "a function with a mark", swap(t, arm, long, "_connect$NOCANCEL"), "it imports connect")
	want(t, "a newer minimum", since(t, arm, 14<<16|2<<8), "needs macOS 14.2")
	want(t, "the same minimum", since(t, arm, 14<<16), "")

	intel := build(t, "darwin", "amd64", `package main

import "net"

func main() { net.Dial("tcp", "localhost:1") }
`)
	want(t, "a program that connects", intel, "can open connections")
	want(t, "both processors, one of which connects", universal(arm, intel), "CpuAmd64: the program can open connections")
	want(t, "both processors", universal(arm, arm), "")
}

// since changes the oldest macOS the program says it runs on.
func since(t *testing.T, data []byte, version uint32) []byte {
	t.Helper()
	data = bytes.Clone(data)
	for _, size := range []uint32{24, 32} {
		var head []byte
		for _, n := range []uint32{0x32, size, 1} { // LC_BUILD_VERSION for macOS
			head = binary.LittleEndian.AppendUint32(head, n)
		}
		if i := bytes.Index(data, head); i >= 0 {
			binary.LittleEndian.PutUint32(data[i+len(head):], version)
			return data
		}
	}
	t.Fatal("the program names no macOS version")
	return nil
}

// universal joins programs as lipo does.
func universal(programs ...[]byte) []byte {
	const page = 1 << 14
	head := binary.BigEndian.AppendUint32(nil, 0xcafebabe)
	head = binary.BigEndian.AppendUint32(head, uint32(len(programs)))
	var body []byte
	for i, p := range programs {
		// The processor's variant only has to differ between the two.
		cpu := binary.LittleEndian.Uint32(p[4:])
		for _, n := range []uint32{cpu, uint32(i), uint32(page + len(body)), uint32(len(p)), 14} {
			head = binary.BigEndian.AppendUint32(head, n)
		}
		body = append(body, p...)
		body = append(body, make([]byte, page-len(body)%page)...)
	}
	return append(append(head, make([]byte, page-len(head))...), body...)
}

func TestWhatCannotBeRead(t *testing.T) {
	want(t, "text", []byte("#!/bin/sh\necho hello, this is no program\n"), "not a program")
	want(t, "nothing", nil, "not a program")
	want(t, "a cut-off Windows program", []byte("MZ and no more"), "EOF")
	want(t, "a Linux program without imports", build(t, "linux", "amd64", quiet), "no imports found")
}
