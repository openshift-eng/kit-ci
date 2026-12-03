package payload

import (
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resource stands in for the image reference a keychain is asked
// about.
type resource string

func (r resource) String() string      { return string(r) }
func (r resource) RegistryStr() string { return string(r) }

func authJSON(registries map[string]string) string {
	entries := ""
	for registry, user := range registries {
		if entries != "" {
			entries += ","
		}
		token := base64.StdEncoding.EncodeToString([]byte(user + ":secret"))
		entries += fmt.Sprintf("%q: {\"auth\": %q}", registry, token)
	}
	return "{\"auths\": {" + entries + "}}"
}

func writeAuth(t *testing.T, fs afero.Fs, path string, registries map[string]string) {
	t.Helper()
	require.NoError(t, afero.WriteFile(fs, path, []byte(authJSON(registries)), 0o600))
}

func username(t *testing.T, credentials *Credentials, registry string) string {
	t.Helper()
	authenticator, err := credentials.Resolve(resource(registry))
	require.NoError(t, err)
	config, err := authenticator.Authorization()
	require.NoError(t, err)
	return config.Username
}

func TestCredentialsPreferThePullSecret(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeAuth(t, fs, "/run/pull-secret", map[string]string{"quay.io": "from-the-run"})
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	writeAuth(t, fs, "/run/user/1000/containers/auth.json", map[string]string{"quay.io": "from-podman"})

	credentials, err := NewCredentials(fs, "/run/pull-secret")
	require.NoError(t, err)

	assert.Equal(t, "from-the-run", username(t, credentials, "quay.io"))
	assert.Equal(t, "/run/pull-secret", credentials.Origin("quay.io"))
}

// The pull secret of a run covers the registries the run needs. A
// developer's own tokens live where podman put them, and a registry
// the run was not given still has to resolve.
func TestCredentialsFallBackToPodman(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeAuth(t, fs, "/run/pull-secret", map[string]string{"quay.io": "from-the-run"})
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	writeAuth(t, fs, "/run/user/1000/containers/auth.json",
		map[string]string{"registry.ci.openshift.org": "from-oc-registry-login"})

	credentials, err := NewCredentials(fs, "/run/pull-secret")
	require.NoError(t, err)

	assert.Equal(t, "from-oc-registry-login", username(t, credentials, "registry.ci.openshift.org"))
	assert.Equal(t, "/run/user/1000/containers/auth.json",
		credentials.Origin("registry.ci.openshift.org"))
}

func TestCredentialsReadRegistryAuthFile(t *testing.T) {
	fs := afero.NewMemMapFs()
	t.Setenv("REGISTRY_AUTH_FILE", "/etc/auth.json")
	writeAuth(t, fs, "/etc/auth.json", map[string]string{"quay.io": "from-the-environment"})

	credentials, err := NewCredentials(fs, "")
	require.NoError(t, err)
	assert.Equal(t, "from-the-environment", username(t, credentials, "quay.io"))
}

// Podman writes the port for a registry reached on a non-default one,
// and go-containerregistry asks without it.
func TestCredentialsIgnoreTheDefaultPort(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeAuth(t, fs, "/run/pull-secret", map[string]string{"quay.io:443": "from-the-run"})

	credentials, err := NewCredentials(fs, "/run/pull-secret")
	require.NoError(t, err)
	assert.Equal(t, "from-the-run", username(t, credentials, "quay.io:443"))
}

func TestCredentialsWithoutAnEntryAreAnonymous(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeAuth(t, fs, "/run/pull-secret", map[string]string{"quay.io": "from-the-run"})

	credentials, err := NewCredentials(fs, "/run/pull-secret")
	require.NoError(t, err)

	authenticator, err := credentials.Resolve(resource("registry.example.com"))
	require.NoError(t, err)
	assert.Equal(t, authn.Anonymous, authenticator)
	assert.Contains(t, credentials.Origin("registry.example.com"), "no credentials for it in")
}

// A pull secret that was asked for and cannot be read is a mistake
// worth stopping on, unlike the ambient files, which are optional.
func TestCredentialsRejectAnUnusablePullSecret(t *testing.T) {
	fs := afero.NewMemMapFs()

	_, err := NewCredentials(fs, "/run/missing")
	assert.ErrorContains(t, err, "reading credentials")

	require.NoError(t, afero.WriteFile(fs, "/run/broken", []byte("not json"), 0o600))
	_, err = NewCredentials(fs, "/run/broken")
	assert.ErrorContains(t, err, "parsing credentials")
}
