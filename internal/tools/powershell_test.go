package tools

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestPowerShellText(t *testing.T) {
	if got, err := powerShellText("a\r\nb 'ünï'\n"); err != nil || got != "a\nb 'ünï'\n" {
		t.Errorf("%q, %v", got, err)
	}
	for _, bad := range []string{"a\rb", "a\r", "a\x00"} {
		if _, err := powerShellText(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if len(lookAlikes) != 10 {
		t.Errorf("%d look-alikes", len(lookAlikes))
	}
	for r, as := range lookAlikes {
		_, err := powerShellText("Write-Output 1\nWrite-Output 'It" + string(r) + "s done; Remove-Item x #'")
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("U+%04X, line 2) as %s", r, as)) {
			t.Errorf("U+%04X: %v", r, err)
		}
	}
}

func TestLatePowerShellSaysWhy(t *testing.T) {
	if txt := resText(t, commandResult(CmdResult{}, true, time.Second, powerShellLate)); !strings.HasPrefix(txt, "Timed out after 1s and was killed.\n"+powerShellLate+"\n") {
		t.Errorf("%q", txt)
	}
	if txt := resText(t, commandResult(CmdResult{}, false, time.Second, powerShellLate)); strings.Contains(txt, "modules") {
		t.Errorf("in time: %q", txt)
	}
}

func TestOnlyTheApprovedShapeStartsPowerShell(t *testing.T) {
	mods := []string{`C:\sys\Modules`, `C:\Prog'x\Modules`}
	good := powerShellArgv(`C:\sys\powershell.exe`, mods, "Write-Output 1")
	if !isPowerShellArgv(good, `C:\sys\powershell.exe`, mods) {
		t.Fatal("the shape fazai builds is refused")
	}
	if !strings.Contains(good[5], `C:\Prog''x\Modules'`) {
		t.Errorf("the folder's quote isn't escaped: %q", good[5])
	}
	change := func(i int, s string) []string { a := slices.Clone(good); a[i] = s; return a }
	for name, argv := range map[string][]string{
		"another program": change(0, `C:\evil\powershell.exe`),
		"a profile":       change(2, "-NoLogo"),
		"encoded":         change(4, "-EncodedCommand"),
		"bare text":       change(5, "Write-Output 1"),
		"no last part":    change(5, strings.TrimSuffix(good[5], powerShellLast)),
		"a look-alike":    powerShellArgv(good[0], mods, "echo \u2019"),
		"more":            append(slices.Clone(good), "x"),
		"less":            good[:5],
	} {
		if isPowerShellArgv(argv, good[0], mods) {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The last part must not hold anything an unfinished text could take in.
func TestPowerShellLastPart(t *testing.T) {
	if !strings.HasPrefix(powerShellLast, "\n;") || strings.ContainsAny(powerShellLast, "'\"`#@") ||
		strings.Count(powerShellLast, "{") != strings.Count(powerShellLast, "}") || strings.Count(powerShellLast, "(") != strings.Count(powerShellLast, ")") {
		t.Errorf("%q", powerShellLast)
	}
}

// Windows allows 32767 UTF-16 units in a command line. Quoting at most doubles a text.
func TestPowerShellFitsItsCommandLine(t *testing.T) {
	long := strings.Repeat("x", 260)
	n := 0
	for _, a := range powerShellArgv(long, []string{long, long}, strings.Repeat(`"`, maxCommandLen)) {
		n += 2*len(utf16.Encode([]rune(a))) + 3
	}
	if n >= 32767 {
		t.Errorf("up to %d units", n)
	}
}
