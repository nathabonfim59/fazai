package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

func TestProgramsOthersCanChange(t *testing.T) {
	sid, err := winsys.CurrentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	mine := "D:P(A;OICI;FA;;;" + sid.String() + ")"
	everyone := mine + "(A;OICI;0x1301bf;;;WD)"
	acl := func(p, sddl string) {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
			t.Fatal(err)
		}
	}
	program, err := os.ReadFile(filepath.Join(systemPath(), "hostname.exe"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "bin")
	tool := filepath.Join(dir, "shared-tool.exe")
	writeFile(t, tool, string(program))
	acl(dir, mine)
	acl(tool, mine)
	r := newRig(t, func(o *Options) {
		env := []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + dir + ";" + systemPath()}
		o.Environ = func() []string { return env }
		o.RunProcess = func(_ context.Context, c tools.Cmd) (tools.CmdResult, error) {
			return tools.CmdResult{Stdout: []byte(c.Argv[0])}, nil
		}
	}).start()
	run := func(name string) (string, error) {
		return r.eval(`{"commands":["`+name+`"]}`, `return fazai.run({"`+name+`"}).stdout`)
	}
	for name, in := range map[string]string{"shared-tool": dir, "hostname": systemPath()} { // the user's, and one of Windows'
		if out, err := run(name); err != nil || !strings.EqualFold(out, filepath.Join(in, name+".exe")) {
			t.Errorf("%s: %q %v", name, out, err)
		}
	}
	acl(tool, everyone)
	_, err = run("shared-tool")
	wantErr(t, err, "can be changed by other users")
	acl(tool, mine)
	acl(dir, everyone)
	_, err = run("shared-tool")
	wantErr(t, err, "isn't installed")

	// An npm program is as safe as the script it starts.
	acl(dir, mine)
	script := filepath.Join(dir, "node_modules", "x", "cli.js")
	writeFile(t, script, "")
	writeFile(t, filepath.Join(dir, "node.exe"), string(program))
	writeFile(t, filepath.Join(dir, "npmtool.cmd"), "@\"%~dp0\\node.exe\" \"%~dp0\\node_modules\\x\\cli.js\" %*\r\n")
	for _, p := range []string{"node.exe", "npmtool.cmd", "node_modules", `node_modules\x`, `node_modules\x\cli.js`} {
		acl(filepath.Join(dir, p), mine)
	}
	cmd := filepath.Join(dir, "npmtool.cmd")
	if err := trustedProgram(cmd, nil); err != nil {
		t.Error(err)
	}
	for _, p := range []string{script, filepath.Dir(script), filepath.Join(dir, "node.exe")} {
		acl(p, everyone)
		if trustedProgram(cmd, nil) == nil {
			t.Errorf("%s can be changed by everyone", p)
		}
		acl(p, mine)
	}
}
