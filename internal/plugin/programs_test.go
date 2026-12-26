package plugin

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Copies of this test program stand in for programs people have, on every system. What one does goes
// by its name.
func TestMain(m *testing.M) {
	name, _, _ := strings.Cut(filepath.Base(os.Args[0]), ".")
	switch name {
	case "hello-tool":
		cwd, _ := os.Getwd()
		in, _ := io.ReadAll(os.Stdin)
		fmt.Printf("%s\n%s\n%s", strings.Join(os.Args[1:], " "), cwd, in)
		fmt.Fprintln(os.Stderr, strings.Join(os.Environ(), "\n"))
		os.Exit(3)
	case "spawner":
		if len(os.Args) == 1 {
			time.Sleep(5 * time.Minute)
			os.Exit(0)
		}
		self, err := os.Executable()
		if err != nil {
			panic(err)
		}
		child := exec.Command(self)
		if err := child.Start(); err != nil {
			panic(err)
		}
		if err := os.WriteFile(os.Args[1], []byte(fmt.Sprint(child.Process.Pid)), 0o600); err != nil {
			panic(err)
		}
		_ = child.Wait()
		os.Exit(0)
	case "helper":
		fmt.Println("planted")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// asProgram is the file name of a program.
func asProgram(p string) string {
	if runtime.GOOS == "windows" {
		return p + ".exe"
	}
	return p
}

// standIn puts a copy of this program at p, as a program, and returns where.
func standIn(t *testing.T, p string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	p = asProgram(p)
	writeFile(t, p, string(data))
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// systemPlace is a folder of the system's.
var systemPlace = map[bool]string{false: "/etc", true: "C:/Windows"}[runtime.GOOS == "windows"]
