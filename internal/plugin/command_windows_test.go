package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// aclRig is a plugin with one folder of its own in PATH and a program in it. Its acls set who may
// change something; the folder's is not handed down, so what is in it keeps its own.
type aclRig struct {
	t              *testing.T
	dir, tool      string
	mine, everyone string
	run            func(name string) (string, error)
}

func newACLRig(t *testing.T) *aclRig {
	t.Helper()
	sid, err := winsys.CurrentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	a := &aclRig{t: t, dir: filepath.Join(t.TempDir(), "bin"), mine: "D:P(A;;FA;;;" + sid.String() + ")"}
	a.everyone = a.mine + "(A;;0x1301bf;;;WD)"
	program, err := os.ReadFile(filepath.Join(systemPath(), "hostname.exe"))
	if err != nil {
		t.Fatal(err)
	}
	a.tool = filepath.Join(a.dir, "shared-tool.exe")
	writeFile(t, a.tool, string(program))
	a.acl(a.dir, a.mine)
	a.acl(a.tool, a.mine)
	r := newRig(t, func(o *Options) {
		env := []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + a.dir + ";" + systemPath()}
		o.Environ = func() []string { return env }
		o.RunProcess = func(_ context.Context, c tools.Cmd) (tools.CmdResult, error) {
			return tools.CmdResult{Stdout: []byte(c.Argv[0])}, nil
		}
	}).start()
	a.run = func(name string) (string, error) {
		return r.eval(`{"commands":["`+name+`"]}`, `return fazai.run({"`+name+`"}).stdout`)
	}
	return a
}

func (a *aclRig) acl(p, sddl string) {
	a.t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		a.t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		a.t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		a.t.Fatal(err)
	}
}

// only makes sure that others can change the one path and not the other.
func (a *aclRig) only(open, closed string) {
	a.t.Helper()
	if err := winsys.CheckWriters(open); !errors.Is(err, winsys.ErrOthersCanWrite) {
		a.t.Fatalf("%s should be open to others: %v", open, err)
	}
	if err := winsys.CheckWriters(closed); err != nil {
		a.t.Fatalf("%s should be closed to others: %v", closed, err)
	}
}

func TestTrustedPrograms(t *testing.T) {
	a := newACLRig(t)
	for name, in := range map[string]string{"shared-tool": a.dir, "hostname": systemPath()} { // the user's, and one of Windows'
		if out, err := a.run(name); err != nil || !strings.EqualFold(out, filepath.Join(in, name+".exe")) {
			t.Errorf("%s: %q %v", name, out, err)
		}
	}
}

// The folder has two guards: PATH leaves it out, and a program found in it some other way, such as
// through a link, is refused.
func TestOnlyTheFolderIsUntrusted(t *testing.T) {
	a := newACLRig(t)
	a.acl(a.dir, a.everyone)
	a.only(a.dir, a.tool)
	_, err := a.run("shared-tool")
	wantErr(t, err, "isn't installed")
	if err := trustedProgram(a.tool, nil); !errors.Is(err, winsys.ErrOthersCanWrite) {
		t.Errorf("a program in a folder others can write to: %v", err)
	}
}

func TestOnlyTheProgramIsUntrusted(t *testing.T) {
	a := newACLRig(t)
	a.acl(a.tool, a.everyone)
	a.only(a.tool, a.dir)
	_, err := a.run("shared-tool")
	wantErr(t, err, "can be changed by other users")
}

// An npm program is as safe as the script it starts.
func TestNpmProgramsOthersCanChange(t *testing.T) {
	a := newACLRig(t)
	dir, acl, mine, everyone := a.dir, a.acl, a.mine, a.everyone
	script := filepath.Join(dir, "node_modules", "x", "cli.js")
	writeFile(t, script, "")
	writeFile(t, filepath.Join(dir, "node.exe"), "MZ")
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
