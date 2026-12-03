package store

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCacheUnderRoot(t *testing.T) {
	paths := NewPaths("/data/kit-ci")
	assert.Equal(t, filepath.Join("/data/kit-ci", "cache"), paths.Cache())
}

func TestDefaultPathsIsNotKit(t *testing.T) {
	paths, err := DefaultPaths()
	require.NoError(t, err)
	assert.Equal(t, "openshift-kit-ci", filepath.Base(paths.Root),
		"kit-ci must not share its state directory with kit")
}
