package winsys

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The windows-live job in ci.yml names every live test, and each has to run there. A new one that
// nobody added would never run anywhere but in Windows Sandbox.
func TestTheLiveJobNamesEveryLiveTest(t *testing.T) {
	const root = "../.."
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, job, ok := strings.Cut(string(b), "\n  windows-live:\n")
	if !ok {
		t.Fatal("ci.yml has no windows-live job")
	}
	job, _, _ = strings.Cut(job, "\n  macos-live:\n")
	left := map[string]string{
		"TestSandboxHUDTarget":      "the helper process of TestSandboxHUD",
		"TestLiveInputNeedsSandbox": "checks that the gate refuses, so it skips there",
		"TestLiveInputNeedsOptIn":   "runs everywhere",
	}
	test := regexp.MustCompile(`(?m)^func (Test\w+)\(`)
	gate := regexp.MustCompile(`\b(RequireLiveInput|LiveInputAllowed|requireLiveWin32|startLiveStage|startLivePages)\(|"FAZAI_LIVE_(WIN32|WEBVIEW)"`)
	found := 0
	err = filepath.WalkDir(filepath.Join(root, "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, "_windows_test.go") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		at := test.FindAllSubmatchIndex(src, -1)
		for _, m := range at {
			name, body := string(src[m[2]:m[3]]), string(src[m[0]:])
			if end := strings.Index(body, "\n}"); end >= 0 {
				body = body[:end]
			}
			if left[name] != "" || !gate.MatchString(body) {
				continue
			}
			found++
			if !strings.Contains(job, "'"+name+"'") {
				t.Errorf("%s in %s isn't in the windows-live job", name, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 20 {
		t.Errorf("found only %d live tests: has the gate another name?", found)
	}
}
