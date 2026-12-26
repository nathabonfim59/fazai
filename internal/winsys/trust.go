package winsys

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

// ErrOthersCanWrite reports a file or folder that someone other than the user and this computer's
// administrators can change, or whose permissions can't be judged.
var ErrOthersCanWrite = errors.New("can be changed by others")

const (
	sidTrustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	sidCreatorOwner     = "S-1-3-0" // only a template for what is created inside; matches nobody itself
	sidOwnerRights      = "S-1-3-4" // the owner, who is judged on its own
)

// More ACE types and flags from winnt.h. A callback ACE has the layout of a plain one, with a
// condition after the SID.
const (
	aceTypeDeniedObject    = 0x6
	aceTypeAllowedCallback = 0x9
	aceTypeDeniedCallback  = 0xA
	aceTypeDeniedCallbackO = 0xC
	aceFlagInheritOnly     = 0x8
)

// changeMask is every right that lets its holder change a file, or put, replace or remove one in
// a folder: the write rights (data, append, extended attributes, attributes, as the last can turn
// a file into a link), delete child, delete, change the DACL or the owner, and the generic forms.
const changeMask = 0x2 | 0x4 | 0x10 | 0x100 | 0x40 | 0x10000 | 0x40000 | 0x80000 | 0x10000000 | 0x40000000

// checkWriters fails closed: the owner, who can always change the DACL, and everyone with a right
// in changeMask must be the user or an administrator. Unlike checkPrivate it lets anyone read.
// Deny ACEs aren't counted in anyone's favor, and the condition of a callback ACE is taken as met.
func checkWriters(v securityView, user string) error {
	switch {
	case user == "":
		return fmt.Errorf("no current user SID: %w", ErrOthersCanWrite)
	case !mayWrite(v.Owner, user):
		return fmt.Errorf("owned by %q: %w", v.Owner, ErrOthersCanWrite)
	case !v.DACLPresent:
		return fmt.Errorf("has no DACL: %w", ErrOthersCanWrite)
	}
	for i, e := range v.ACEs {
		switch e.Type {
		case aceTypeDenied, aceTypeDeniedObject, aceTypeDeniedCallback, aceTypeDeniedCallbackO:
		case aceTypeAllowed, aceTypeAllowedCallback:
			if e.Flags&aceFlagInheritOnly != 0 || e.Mask&changeMask == 0 {
				continue
			}
			if !mayWrite(e.SID, user) && !appSID(e.SID) && e.SID != sidCreatorOwner && e.SID != sidOwnerRights {
				return fmt.Errorf("ACE %d lets %q write: %w", i, e.SID, ErrOthersCanWrite)
			}
		default:
			return fmt.Errorf("ACE %d has unsupported type %#x: %w", i, e.Type, ErrOthersCanWrite)
		}
	}
	return nil
}

// mayWrite accepts the user and the accounts that can change any file anyway.
func mayWrite(sid, user string) bool {
	return trustedSID(sid, user) || sid == sidTrustedInstaller || adminAccount(sid)
}

// adminAccount recognizes the built-in Administrator account of a computer or domain and the
// Domain Admins and Enterprise Admins groups by their fixed last number.
func adminAccount(sid string) bool {
	rest, ok := strings.CutPrefix(sid, "S-1-5-21-")
	if p := strings.Split(rest, "-"); ok && len(p) == 4 {
		return p[3] == "500" || p[3] == "512" || p[3] == "519"
	}
	return false
}

// appSID recognizes app packages and capabilities. Windows checks these on top of the account an
// app runs as, so such an ACE never lets another user in.
func appSID(sid string) bool {
	return strings.HasPrefix(sid, "S-1-15-2-") || strings.HasPrefix(sid, "S-1-15-3-")
}

// tagAppExecLink is IO_REPARSE_TAG_APPEXECLINK: an app execution alias, the empty file Windows
// puts in the user's WindowsApps folder for a Store or MSIX program.
const tagAppExecLink = 0x8000001b

// parseAppExecLink returns the program an alias starts. b is a REPARSE_DATA_BUFFER: tag, data
// length and a reserved word, then a version and NUL-terminated UTF-16 strings, of which the
// third is the program's path.
func parseAppExecLink(b []byte) (string, error) {
	if len(b) < 12 || binary.LittleEndian.Uint32(b) != tagAppExecLink {
		return "", errors.New("not an app execution alias")
	}
	end := 8 + int(binary.LittleEndian.Uint16(b[4:]))
	if end < 12 || end > len(b) {
		return "", errors.New("app execution alias is cut short")
	}
	var units []uint16
	for i := 12; i+1 < end; i += 2 {
		units = append(units, binary.LittleEndian.Uint16(b[i:]))
	}
	parts := strings.Split(string(utf16.Decode(units)), "\x00")
	if len(parts) < 4 || parts[2] == "" { // the fourth is what follows the path's NUL
		return "", errors.New("app execution alias names no program")
	}
	return parts[2], nil
}
