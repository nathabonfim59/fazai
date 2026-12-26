package config

import (
	"fmt"
	"path/filepath"
)

// PrivateDir is a folder of private files below fazai's state directory, for packages that keep
// their own state (the plugin system). It has the same rules as the Store: 0700 folders, 0600
// files written atomically, no symlink followed (Windows: a DACL that grants only the user).
type PrivateDir struct {
	base string
	sub  []string
}

// NewPrivateDir names base/sub…; base must be absolute. Nothing is created.
func NewPrivateDir(base string, sub ...string) (PrivateDir, error) {
	if !filepath.IsAbs(base) {
		return PrivateDir{}, fmt.Errorf("config: directory %q is not absolute", base)
	}
	return PrivateDir{base: filepath.Clean(base), sub: append([]string(nil), sub...)}, nil
}

// Sub names a folder inside d.
func (d PrivateDir) Sub(elem ...string) PrivateDir {
	return PrivateDir{base: d.base, sub: append(append([]string(nil), d.sub...), elem...)}
}

// Path is the folder's path.
func (d PrivateDir) Path() string { return privatePath{base: d.base, sub: d.sub}.dir() }

func (d PrivateDir) file(name string) (privatePath, error) {
	if name == "" || name != filepath.Base(name) || !filepath.IsLocal(name) {
		return privatePath{}, fmt.Errorf("config: %q is not a file name", name)
	}
	return privatePath{base: d.base, sub: d.sub, name: name}, nil
}

// Ensure creates the folder and checks that it is a real, private one. kind names it in errors.
func (d PrivateDir) Ensure(kind string) (string, error) {
	return ensurePrivateDir(kind, d.base, d.sub...)
}

// Read reads a file of at most limit bytes. A missing one is fs.ErrNotExist.
func (d PrivateDir) Read(name string, limit int64) ([]byte, error) {
	p, err := d.file(name)
	if err != nil {
		return nil, err
	}
	if err := checkPrivateDir("private", d.base, d.sub...); err != nil {
		return nil, err
	}
	return readPrivateFile(p, limit)
}

// Write replaces a file atomically, creating the folder when needed.
func (d PrivateDir) Write(name, kind string, data []byte) error {
	p, err := d.file(name)
	if err != nil {
		return err
	}
	return writePrivateFile(p, kind, data)
}

// Remove deletes a file; a missing one is fine.
func (d PrivateDir) Remove(name, what string) error {
	p, err := d.file(name)
	if err != nil {
		return err
	}
	return removePrivateFile(p, what)
}

// StateDir is the folder for state fazai keeps on this computer (history, plugins).
func StateDir() (string, error) { return defaultDir(stateRole) }

// ConfigDir is the folder that holds the settings.
func ConfigDir() (string, error) { return defaultDir(configRole) }
