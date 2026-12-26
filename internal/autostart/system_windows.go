package autostart

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\`
)

// System is the user's Run key.
func System() (Host, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("autostart: %w", err)
	}
	folder, err := windows.KnownFolderPath(windows.FOLDERID_Startup, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return nil, fmt.Errorf("autostart: find the Startup folder: %w", err)
	}
	return &runKey{reg: userRegistry{run: runPath, approval: approvedPath, name: runValue, folder: folder}, exe: exe}, nil
}

// userRegistry is the value name of two keys of HKEY_CURRENT_USER, and the Startup folder.
type userRegistry struct{ run, approval, name, folder string }

func (u userRegistry) command() (cmd string, ok bool, err error) {
	err = u.open(u.run, registry.QUERY_VALUE, func(k registry.Key) (err error) {
		cmd, _, err = k.GetStringValue(u.name)
		return err
	})
	if errors.Is(err, registry.ErrUnexpectedType) {
		return "", true, nil // not fazai's
	}
	return cmd, cmd != "", missing(err)
}

func (u userRegistry) setCommand(cmd string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, u.run, registry.SET_VALUE)
	if err != nil {
		return err
	}
	return errors.Join(k.SetStringValue(u.name, cmd), k.Close())
}

func (u userRegistry) deleteCommand() error {
	return missing(u.open(u.run, registry.SET_VALUE, func(k registry.Key) error { return k.DeleteValue(u.name) }))
}

func (u userRegistry) approved() ([]byte, error) { return u.bytes("Run", u.name) }

func (u userRegistry) deleteApproved() error {
	return missing(u.open(u.approval+"Run", registry.SET_VALUE, func(k registry.Key) error { return k.DeleteValue(u.name) }))
}

// shortcuts goes by the name: a shortcut Windows makes for fazai.exe is "fazai" or "fazai - Shortcut",
// in the user's language.
func (u userRegistry) shortcuts() ([]string, error) {
	files, err := os.ReadDir(u.folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		name := strings.ToLower(f.Name())
		if !strings.HasPrefix(name, "fazai") || filepath.Ext(name) != ".lnk" {
			continue
		}
		b, err := u.bytes("StartupFolder", f.Name())
		if err != nil {
			return nil, err
		}
		if !switchedOff(b) {
			out = append(out, filepath.Join(u.folder, f.Name()))
		}
	}
	return out, nil
}

func (u userRegistry) bytes(key, name string) (b []byte, err error) {
	err = u.open(u.approval+key, registry.QUERY_VALUE, func(k registry.Key) (err error) {
		b, _, err = k.GetBinaryValue(name)
		return err
	})
	return b, missing(err)
}

func (userRegistry) open(path string, access uint32, do func(registry.Key) error) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, access)
	if err != nil {
		return err
	}
	return errors.Join(do(k), k.Close())
}

// missing makes a key or a value that isn't there no error.
func missing(err error) error {
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}
