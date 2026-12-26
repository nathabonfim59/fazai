package winsys

import (
	"encoding/binary"
	"errors"
	"testing"
	"unicode/utf16"
)

func TestCheckWriters(t *testing.T) {
	const (
		everyone = "S-1-1-0"
		authed   = "S-1-5-11"
		users    = "S-1-5-32-545"
		other    = "S-1-5-21-1-2-3-1002"
		rx       = 0x1200a9
		full     = 0x1f01ff
	)
	a := func(sid string, mask uint32) ace { return ace{Type: aceTypeAllowed, Mask: mask, SID: sid} }
	inheritOnly := func(e ace) ace { e.Flags = 0x0b; return e }
	view := func(owner string, aces ...ace) securityView {
		return securityView{Owner: owner, DACLPresent: true, ACEs: aces}
	}
	callback := func(e ace) ace { e.Type = aceTypeAllowedCallback; return e }
	for _, tt := range []struct {
		name string
		v    securityView
		ok   bool
	}{
		// The ACLs of ordinary installs.
		{"Program Files", view(sidTrustedInstaller, a(sidTrustedInstaller, full), a(sidLocalSystem, 0x1301bf), a(sidAdministrators, 0x1301bf),
			a(users, rx), inheritOnly(a(sidCreatorOwner, 0x10000000)), a("S-1-15-2-1", rx)), true},
		{"the user's own folder", view(testUser, a(sidLocalSystem, full), a(sidAdministrators, full), a(testUser, full)), true},
		{"administrators' folder others read", view(sidAdministrators, a(sidAdministrators, full), a(users, rx), a(everyone, rx)), true},
		{"built-in and domain administrators", view("S-1-5-21-7-8-9-500", a("S-1-5-21-7-8-9-512", full), a("S-1-5-21-7-8-9-519", full)), true},
		{"app packages and capabilities", view(testUser, a(testUser, full), a("S-1-15-2-1", full), a("S-1-15-3-1024-1", full)), true},
		{"rights of the owner", view(testUser, a(sidOwnerRights, full)), true},
		{"what others may write goes to new files only", view(testUser, a(testUser, full), inheritOnly(a(users, full))), true},
		{"conditional read", view(sidAdministrators, callback(a(users, rx))), true},
		{"deny", view(testUser, ace{Type: aceTypeDenied, Mask: full, SID: everyone}, a(testUser, full)), true},

		{"a folder made in C:\\", view(sidAdministrators, a(sidAdministrators, full), a(authed, 0x1301bf)), false},
		{"a folder made in ProgramData", view(sidAdministrators, a(sidAdministrators, full), a(users, 0x116)), false},
		{"everyone, all rights", view(testUser, a(everyone, 0x10000000)), false},
		{"everyone, generic write", view(testUser, a(everyone, 0x40000000)), false},
		{"everyone, add files", view(testUser, a(everyone, 0x2)), false},
		{"everyone, append", view(testUser, a(everyone, 0x4)), false},
		{"everyone, delete child", view(testUser, a(everyone, 0x40)), false},
		{"everyone, delete", view(testUser, a(everyone, 0x10000)), false},
		{"everyone, change the DACL", view(testUser, a(everyone, 0x40000)), false},
		{"everyone, take ownership", view(testUser, a(everyone, 0x80000)), false},
		{"another user", view(testUser, a(testUser, full), a(other, 0x2)), false},
		{"owned by another user", view(other, a(testUser, full)), false},
		{"a user who looks like an administrator", view(testUser, a("S-1-5-21-7-8-1500", full)), false},
		{"a denied user is not counted out", view(testUser, ace{Type: aceTypeDenied, Mask: full, SID: other}, a(other, full)), false},
		{"conditional write", view(testUser, callback(a(users, full))), false},
		{"unknown ACE", view(testUser, a(testUser, full), ace{Type: 0x5}), false},
		{"ACE without SID", view(testUser, a("", full)), false},
		{"no owner", view("", a(testUser, full)), false},
		{"no DACL", securityView{Owner: testUser}, false},
	} {
		err := checkWriters(tt.v, testUser)
		if tt.ok && err != nil || !tt.ok && !errors.Is(err, ErrOthersCanWrite) {
			t.Errorf("%s: %v, want ok %v", tt.name, err, tt.ok)
		}
	}
	if err := checkWriters(view(testUser), ""); !errors.Is(err, ErrOthersCanWrite) {
		t.Errorf("no current user: %v", err)
	}
}

// appExecLink is the reparse data of an alias to program.
func appExecLink(program string) []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b, tagAppExecLink)
	binary.LittleEndian.PutUint32(b[8:], 3)
	for _, s := range []string{"Pkg_1abc", "Pkg_1abc!App", program, "0"} {
		for _, u := range utf16.Encode([]rune(s + "\x00")) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
	}
	binary.LittleEndian.PutUint16(b[4:], uint16(len(b)-8))
	return b
}

func TestParseAppExecLink(t *testing.T) {
	const prog = `C:\Program Files\WindowsApps\Pkg_1.0_x64__1abc\tôol.exe`
	good := appExecLink(prog)
	if got, err := parseAppExecLink(good); err != nil || got != prog {
		t.Fatalf("%q %v", got, err)
	}
	for i := range good {
		if got, err := parseAppExecLink(good[:i]); err == nil {
			t.Fatalf("cut at %d: %q", i, got)
		}
	}
	link := appExecLink(prog)
	link[0] = 0x0c // a symbolic link's tag
	short := appExecLink(prog)
	binary.LittleEndian.PutUint16(short[4:], 60) // ends inside the strings
	for name, b := range map[string][]byte{"other tag": link, "ends early": short, "no program": appExecLink("")} {
		if got, err := parseAppExecLink(b); err == nil {
			t.Errorf("%s: %q", name, got)
		}
	}
}
