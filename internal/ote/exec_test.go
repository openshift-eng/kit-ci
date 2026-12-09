package ote

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/payload"
)

// script writes an executable standing in for a test extension. The
// rest of the package is tested against canned answers; these run a
// real process, so the exec path is covered too.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tests-ext")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755))
	return path
}

func TestCommandReturnsStdout(t *testing.T) {
	path := script(t, `echo "$@"`)

	stdout, err := Command{}.Run(context.Background(), path, []string{"list", "-o", "jsonl"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "list -o jsonl\n", string(stdout))
}

// What an extension says on standard error is the only explanation
// there is when it refuses, so a failure has to carry it.
func TestCommandFailureCarriesStderr(t *testing.T) {
	path := script(t, `echo "component not found: mco" >&2; exit 1`)

	_, err := Command{}.Run(context.Background(), path, []string{"info"}, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "component not found: mco")
	assert.ErrorContains(t, err, "info")
}

func TestCommandHonoursCancellation(t *testing.T) {
	path := script(t, `sleep 30`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := Command{}.Run(ctx, path, []string{"list"}, nil)
	assert.Error(t, err)
}

// The whole exchange against a real process: a stand-in extension
// that answers info and list the way the real ones do.
func TestDiscoverAgainstARealProcess(t *testing.T) {
	path := script(t, `
case "$1" in
info) cat <<'JSON'
{"apiVersion":"v1.1","component":{"product":"openshift","type":"payload","name":"machine-config-operator"}}
JSON
;;
list) echo '{"name":"[sig-mco] a test","labels":{},"lifecycle":"blocking"}' ;;
esac`)

	found, err := Discover(context.Background(), Command{},
		[]payload.Binary{{Source: "machine-config-operator", Path: path}})
	require.NoError(t, err)
	require.Len(t, found.Tests, 1)

	assert.Equal(t, "[sig-mco] a test", found.Tests[0].Name)
	assert.Equal(t, "openshift:payload:machine-config-operator", found.Tests[0].Source)
	assert.Equal(t, path, found.Extensions[0].Binary)
}

func TestDiscoverRejectsSomethingThatIsNotAnExtension(t *testing.T) {
	path := script(t, `echo "usage: $0 [options]" >&2; exit 2`)

	_, err := Discover(context.Background(), Command{},
		[]payload.Binary{{Source: "some-component", Path: path}})
	assert.ErrorContains(t, err, "some-component does not answer as a test extension")
}
