package autostart

import (
	"errors"
	"testing"
)

type fakeRegistry struct {
	cmd   *string
	off   []byte
	links []string
	err   error
}

func (f *fakeRegistry) command() (string, bool, error) {
	if f.cmd == nil {
		return "", false, f.err
	}
	return *f.cmd, true, f.err
}
func (f *fakeRegistry) setCommand(c string) error    { f.cmd = &c; return f.err }
func (f *fakeRegistry) deleteCommand() error         { f.cmd = nil; return f.err }
func (f *fakeRegistry) approved() ([]byte, error)    { return f.off, nil }
func (f *fakeRegistry) deleteApproved() error        { f.off = nil; return nil }
func (f *fakeRegistry) shortcuts() ([]string, error) { return f.links, nil }

func TestRunKey(t *testing.T) {
	f := &fakeRegistry{}
	r := &runKey{reg: f, exe: `C:\Users\Zé Maria\fazai.exe`}
	want(t, r, false, Plain)
	set(t, r, true)
	want(t, r, true, Plain)
	if *f.cmd != `"C:\Users\Zé Maria\fazai.exe" daemon` {
		t.Errorf("command %s", *f.cmd)
	}
	f.off = []byte{3, 0, 0, 0} // turned off in Task Manager
	want(t, r, false, Plain)
	set(t, r, true)
	want(t, r, true, Plain)
	f.off = []byte{2, 0, 0, 0} // off and on again there
	want(t, r, true, Plain)

	other := `"D:\old\fazai.exe" daemon`
	f.cmd = &other
	if st := want(t, r, true, OtherCopy); st.Detail != `D:\old\fazai.exe` {
		t.Errorf("other copy %q", st.Detail)
	}
	set(t, r, true)
	want(t, r, true, Plain)
	set(t, r, false)
	want(t, r, false, Plain)
	if f.cmd != nil || f.off != nil {
		t.Errorf("left %v, %v", f.cmd, f.off)
	}
	set(t, r, false)
}

// A download keeps the name it came with.
func TestRunKeyOfARenamedFile(t *testing.T) {
	r := &runKey{reg: &fakeRegistry{}, exe: `C:\Downloads\fazai-windows-amd64.exe`}
	set(t, r, true)
	want(t, r, true, Plain)
	set(t, r, false)
	want(t, r, false, Plain)
}

func TestRunKeyLeavesOthersAlone(t *testing.T) {
	for _, cmd := range []string{"", "fazai.exe", `"C:\x\fazai.exe" daemon --demo`, `"C:\x\notfazai.exe" daemon`, `powershell -c "fazai"`} {
		f := &fakeRegistry{cmd: &cmd}
		r := &runKey{reg: f, exe: `C:\fazai.exe`}
		want(t, r, true, Elsewhere)
		for _, on := range []bool{true, false} {
			if err := r.Set(t.Context(), on); !errors.Is(err, ErrElsewhere) || f.cmd == nil || *f.cmd != cmd {
				t.Errorf("%q: set %v: %v", cmd, on, err)
			}
		}
	}
	f := &fakeRegistry{links: []string{`C:\Startup\fazai.lnk`}}
	r := &runKey{reg: f, exe: `C:\fazai.exe`}
	want(t, r, true, Elsewhere)
	set(t, r, false)
	if len(f.links) != 1 {
		t.Error("removed the user's shortcut")
	}
	f.err = errors.New("access denied")
	if _, err := r.State(t.Context()); err == nil {
		t.Error("an unreadable key has a state")
	}
}
