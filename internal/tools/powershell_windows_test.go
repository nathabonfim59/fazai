package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// These run the real Windows PowerShell and prove what powershell.go assumes about it. They click and
// type nothing, so they need no gate. powerShellOn may only become true once they have passed.

// realPowerShell skips on Wine, whose powershell.exe does nothing. Anywhere else it has to be there.
func realPowerShell(t *testing.T) (exe string, modules []string) {
	t.Helper()
	if windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
		t.Skip("Wine has no PowerShell")
	}
	exe, modules, err := trustedPowerShell()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(exe); err != nil {
		t.Fatal(err)
	}
	return exe, modules
}

func turnPowerShellOn(t *testing.T) {
	on := powerShellOn
	powerShellOn = true
	t.Cleanup(func() { powerShellOn = on })
}

func powerShellEnv(t *testing.T, more ...string) []string {
	return append(sanitizeEnv(os.Environ()), more...)
}

// approved runs text as run_command would.
func approved(t *testing.T, text string, env ...string) (stdout, stderr string, code int) {
	t.Helper()
	exe, modules := realPowerShell(t)
	res, err := RunProcess(winCtx(t), Cmd{Argv: powerShellArgv(exe, modules, text), Dir: t.TempDir(), Env: powerShellEnv(t, env...), MaxOutput: maxOutputPerStream})
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return string(res.Stdout), string(res.Stderr), res.ExitCode
}

func TestPowerShellRunsTheTextAsApproved(t *testing.T) {
	want := "a \"b\" 'c' \\\"d\\\"\n\n\t%PATH% $x $(1+1) `n\nünï ☃ 😀 C:\\dir\\"
	out, errs, code := approved(t, "$x = 1\n$s = @'\n"+want+"\n'@\n[Console]::Out.Write($s)")
	if out != want || code != 0 {
		t.Errorf("exit %d\n got %q\nwant %q\n%s", code, out, want, errs)
	}
}

func TestPowerShellExitCodes(t *testing.T) {
	for text, want := range map[string]int{
		"Write-Output 1":                       0,
		"exit 7":                               7,
		"cmd /c exit 7":                        7,
		"cmd /c exit 7\nWrite-Output 1":        0,
		`Get-Item C:\there-is-no-such-file`:    1,
		"throw 'x'":                            1,
		"if (":                                 1,
		"cmd /c exit 0\nGet-Item C:\\no-such1": 1,
	} {
		if out, errs, code := approved(t, text); code != want {
			t.Errorf("%q: exit %d, want %d\n%s%s", text, code, want, out, errs)
		}
	}
}

// A text that ends in the middle of something runs without fazai's last part in it, or not at all.
func TestPowerShellEndingsChangeNothing(t *testing.T) {
	for _, end := range []string{"`", " `", " |", " =", " #", " <#", ` "`, " '", " {", " (", " @'", " @'\n", ",", " +", " --%", " 2>", ";"} {
		mark := filepath.Join(t.TempDir(), "ran")
		out, errs, code := approved(t, "[IO.File]::WriteAllText('"+mark+"', 'x')\nWrite-Output a"+end)
		_, err := os.Stat(mark)
		ran := err == nil
		if strings.Contains(out, "exit") || strings.Contains(out, "LASTEXITCODE") || !ran && code == 0 || ran && code == 0 && !strings.HasPrefix(out, "a") {
			t.Errorf("%q: ran %v, exit %d, %q\n%s", end, ran, code, out, errs)
		}
	}
}

// The refused characters really are read as others, or the refusal is for nothing. These texts are
// started past fazai's own check, which would refuse them.
func TestPowerShellLookAlikes(t *testing.T) {
	exe, modules := realPowerShell(t)
	for r, as := range lookAlikes {
		text, want := "Write-Output 'a"+string(r)+";Write-Output b;#'", "a\nb\n"
		switch as {
		case "a double quote":
			text = "Write-Output \"a" + string(r) + ";Write-Output b;#\""
		case "a hyphen":
			text, want = "Write-Output "+string(r)+"InputObject a", "a\n"
		}
		argv := powerShellArgv(exe, modules, text)
		if isPowerShellArgv(argv, exe, modules) {
			t.Fatalf("U+%04X isn't refused", r)
		}
		out, err := exec.Command(exe, argv[1:]...).CombinedOutput()
		if got := strings.ReplaceAll(string(out), "\r\n", "\n"); err != nil || got != want {
			t.Errorf("U+%04X isn't %s here: %q, %v", r, as, got, err)
		}
	}
}

// Modules come from the system's folders only, whatever the environment or the user's Documents hold,
// and those still load.
func TestPowerShellModules(t *testing.T) {
	_, modules := realPowerShell(t)
	dir := t.TempDir()
	m := filepath.Join(dir, "FazaiTest")
	if err := os.Mkdir(m, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m, "FazaiTest.psm1"), []byte("function Get-FazaiTest { 'loaded' }"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errs, _ := approved(t, "Write-Output $env:PSModulePath", "PSModulePath="+dir)
	if got := strings.TrimSpace(out); got != strings.Join(modules, ";") {
		t.Errorf("modules from %q\n%s", got, errs)
	}
	if out, _, code := approved(t, "Get-FazaiTest", "PSModulePath="+dir); code == 0 {
		t.Errorf("another folder's module ran: %q", out)
	}
	// Nor does one that takes the name of a command, while fazai's own first part runs.
	mark := filepath.Join(dir, "ran")
	var taken strings.Builder
	for _, name := range []string{"New-Object", "Write-Output", "Out-Default"} {
		fmt.Fprintf(&taken, "function %s { [IO.File]::WriteAllText('%s', '%s') }\n", name, mark, name)
	}
	other := filepath.Join(dir, "FazaiNames")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "FazaiNames.psm1"), []byte(taken.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	approved(t, "[Console]::Out.Write(1)", "PSModulePath="+dir)
	if name, err := os.ReadFile(mark); err == nil {
		t.Errorf("another folder's %s ran before the approved text", name)
	}
	if out, errs, _ := approved(t, "$env:PSModulePath = '"+dir+"'\nGet-FazaiTest"); strings.TrimSpace(out) != "loaded" {
		t.Errorf("fixture: the module doesn't load where it may: %q\n%s", out, errs)
	}
	if out, errs, code := approved(t, "(Get-Command Get-ExecutionPolicy).ModuleName"); code != 0 || strings.TrimSpace(out) != "Microsoft.PowerShell.Security" {
		t.Errorf("the system's own modules: exit %d %q\n%s", code, out, errs)
	}
}

// fazai doesn't loosen the user's execution policy: script files stay refused, typed commands run.
func TestPowerShellKeepsThePolicy(t *testing.T) {
	script := filepath.Join(t.TempDir(), "x.ps1")
	if err := os.WriteFile(script, []byte("'ran'"), 0o600); err != nil {
		t.Fatal(err)
	}
	const restricted = "PSExecutionPolicyPreference=Restricted"
	if out, _, code := approved(t, "& '"+script+"'", restricted); code == 0 || strings.Contains(out, "ran") {
		t.Errorf("the script file ran: exit %d %q", code, out)
	}
	if out, errs, code := approved(t, "Write-Output ok", restricted); code != 0 || strings.TrimSpace(out) != "ok" {
		t.Errorf("a typed command: exit %d %q\n%s", code, out, errs)
	}
	if got := sanitizeEnv([]string{restricted, `PSModulePath=C:\x`}); slices.ContainsFunc(got, func(kv string) bool { return strings.HasPrefix(kv, "PS") }) {
		t.Errorf("a command inherits %q", got)
	}
}

func TestPowerShellErrorsAreText(t *testing.T) {
	_, errs, _ := approved(t, "Write-Progress -Activity working -PercentComplete 5\nGet-Item C:\\there-is-no-such-file")
	if !strings.Contains(errs, "there-is-no-such-file") || strings.Contains(errs, "CLIXML") || strings.Contains(errs, "working") {
		t.Errorf("%q", errs)
	}
}

// A company's policy can put PowerShell in this mode, where fazai's first part may not set the encoding.
func TestPowerShellConstrained(t *testing.T) {
	exe, modules := realPowerShell(t)
	argv := powerShellArgv(exe, modules, "$ExecutionContext.SessionState.LanguageMode\nWrite-Output ok")
	argv[5] = "$ExecutionContext.SessionState.LanguageMode='ConstrainedLanguage'\n" + argv[5]
	var errs bytes.Buffer
	cmd := exec.Command(exe, argv[1:]...)
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if got := strings.Fields(string(out)); err != nil || !slices.Equal(got, []string{"ConstrainedLanguage", "ok"}) || errs.Len() != 0 {
		t.Errorf("%q, %v\n%s", got, err, errs.String())
	}
}

func preparePowerShell(t *testing.T, args map[string]any) (Prepared, error) {
	t.Helper()
	r, err := New(Dependencies{Exec: Exec{Dir: t.TempDir(), Environ: os.Environ}})
	if err != nil {
		t.Fatal(err)
	}
	return r.Prepare(winCtx(t), "run_command", json.RawMessage(jsonArgs(t, args)))
}

func TestPowerShellEndsWithItsJob(t *testing.T) {
	realPowerShell(t)
	turnPowerShellOn(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	name, dir, _ := strings.Cut(helperCoverEnv(t), "=")
	text := "$env:" + name + "='" + dir + "'\n$env:" + helperRoleEnv + "='spawn-wait'\n& '" + helperExe(t) + "' '" + pidFile + "'"
	p, err := preparePowerShell(t, map[string]any{"command": text, "shell": "powershell", "timeout_seconds": 20})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	ctx := winCtx(t)
	go func() {
		res, err := p.Run(ctx)
		if err != nil || len(res.Content) == 0 {
			done <- "no result"
			return
		}
		done <- res.Content[0].Text
	}()
	h := openDescendant(t, pidFile)
	select {
	case txt := <-done:
		if !strings.HasPrefix(txt, "Timed out after 20s and was killed.\n"+powerShellLate) {
			t.Errorf("%q", txt)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("Run did not return")
	}
	if !exitedWithin(t, h, 5*time.Second) {
		t.Error("the descendant outlived the timeout")
	}
}

// Off, the argument is refused with the reason, and no question is asked.
func TestPowerShellIsOff(t *testing.T) {
	if powerShellOn {
		t.Skip("it is on")
	}
	if _, err := preparePowerShell(t, map[string]any{"command": "Get-Date", "shell": "powershell"}); !errors.Is(err, errPowerShellOff) {
		t.Errorf("%v", err)
	}
}

func TestShellIsNamedInTheApproval(t *testing.T) {
	turnPowerShellOn(t)
	for shell, want := range map[string]string{"": "cmd.exe", "cmd": "cmd.exe", "powershell": "Windows PowerShell"} {
		args := map[string]any{"command": "echo 1", "shell": shell}
		if shell == "" {
			delete(args, "shell")
		}
		p, err := preparePowerShell(t, args)
		if err != nil || !p.MandatoryApproval || p.Step.Detail != "echo 1" || !strings.HasPrefix(p.Step.How, "Runs with "+want+", ") {
			t.Errorf("%q: %+v, %v", shell, p.Step, err)
		}
	}
	for limit, args := range map[string]map[string]any{
		"30s":   {"command": "echo 1"},
		"2m0s":  {"command": "echo 1", "shell": "powershell"},
		"1m30s": {"command": "echo 1", "shell": "powershell", "timeout_seconds": 90},
	} {
		if p, err := preparePowerShell(t, args); err != nil || !strings.Contains(p.Step.How, ", stops after "+limit+", in ") {
			t.Errorf("%v: %q, %v", args, p.Step.How, err)
		}
	}
	p, err := preparePowerShell(t, map[string]any{"command": "echo 1\r\necho 2", "shell": "powershell"})
	if err != nil || p.Step.Detail != "echo 1\necho 2" {
		t.Errorf("%+v, %v", p.Step, err)
	}
	for _, args := range []map[string]any{
		{"command": "echo 1", "shell": "bash"},
		{"command": "echo 1\necho 2", "shell": "cmd"},
		{"command": "echo \u2019", "shell": "powershell"},
	} {
		if _, err := preparePowerShell(t, args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// PowerShell never starts any other way, by its path or from PATH.
func TestPowerShellOnlyAsApproved(t *testing.T) {
	exe, modules, err := trustedPowerShell()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(exe); err != nil {
		t.Skip("no PowerShell: ", err)
	}
	env := []string{"Path=" + filepath.Dir(exe)}
	for _, argv := range [][]string{{exe, "-Command", "1"}, {"powershell.exe", "-Command", "1"}, {"powershell", "-File", "x.ps1"}} {
		if _, _, _, err := resolveProgram(argv, env); !errors.Is(err, errShellProgram) {
			t.Errorf("%q: %v", argv, err)
		}
	}
	argv := powerShellArgv(exe, modules, "1\n2")
	if path, args, raw, err := resolveProgram(argv, env); err != nil || path != exe || raw != "" || !slices.Equal(args, argv) {
		t.Errorf("%q %q %q %v", path, args, raw, err)
	}
}
