// Package store owns the on-disk locations kit-ci keeps between runs.
// It mirrors the layout kit uses for its own state, under a separate
// root: the two tools cache different things and must never share a
// directory.
package store

import (
	"os"
	"path/filepath"
)

// Paths resolves the locations kit-ci uses within a root directory.
type Paths struct {
	Root string
}

// NewPaths returns Paths rooted at root.
func NewPaths(root string) Paths {
	return Paths{Root: root}
}

// DefaultPaths returns the default paths, rooted at
// ~/.local/share/openshift-kit-ci.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	return NewPaths(filepath.Join(home, ".local", "share", "openshift-kit-ci")), nil
}

// Cache is the directory holding content extracted from images, keyed
// by the digest it came from.
func (p Paths) Cache() string { return filepath.Join(p.Root, "cache") }
