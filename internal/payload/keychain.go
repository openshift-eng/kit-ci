package payload

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/spf13/afero"
)

// Credentials are registry credentials gathered from the files the
// tools around kit-ci keep them in, tried in order: what the run was
// given, then what the ambient configuration holds. Podman is in the
// list because kit itself runs on podman, and `oc registry login`
// writes there, so a developer's freshest token is usually the one
// kit-ci would otherwise be the only tool to miss.
type Credentials struct {
	files   []authFile
	ambient authn.Keychain
}

// authFile is one docker-config file and the registries it covers.
type authFile struct {
	path       string
	registries map[string]authn.AuthConfig
}

// NewCredentials gathers credentials, starting with pullSecret when
// it is set. A file that is named but unreadable is an error; the
// ambient ones are used when present and ignored when not.
func NewCredentials(fs afero.Fs, pullSecret string) (*Credentials, error) {
	credentials := &Credentials{ambient: authn.DefaultKeychain}

	if pullSecret != "" {
		file, err := readAuthFile(fs, pullSecret)
		if err != nil {
			return nil, err
		}
		credentials.files = append(credentials.files, file)
	}

	for _, path := range ambientAuthFiles() {
		if path == pullSecret {
			continue
		}
		file, err := readAuthFile(fs, path)
		if err != nil {
			continue
		}
		credentials.files = append(credentials.files, file)
	}
	return credentials, nil
}

// ambientAuthFiles are the places the surrounding tools keep
// credentials, most specific first. The docker configuration is left
// to the default keychain, which also understands credential helpers.
func ambientAuthFiles() []string {
	var paths []string
	if path := os.Getenv("REGISTRY_AUTH_FILE"); path != "" {
		paths = append(paths, path)
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		paths = append(paths, filepath.Join(dir, "containers", "auth.json"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".config", "containers", "auth.json"))
	}
	return paths
}

func readAuthFile(fs afero.Fs, path string) (authFile, error) {
	data, err := afero.ReadFile(fs, path)
	if err != nil {
		return authFile{}, fmt.Errorf("reading credentials: %w", err)
	}
	var document struct {
		Auths map[string]authn.AuthConfig `json:"auths"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return authFile{}, fmt.Errorf("%s: parsing credentials: %w", path, err)
	}
	return authFile{path: path, registries: document.Auths}, nil
}

// Resolve implements authn.Keychain.
func (c *Credentials) Resolve(resource authn.Resource) (authn.Authenticator, error) {
	if _, config, ok := c.lookup(resource.RegistryStr()); ok {
		return authn.FromConfig(config), nil
	}
	return c.ambient.Resolve(resource)
}

// lookup finds the first file covering a registry. Credentials are
// keyed by host, sometimes with a port, which is how podman writes
// them for a registry reached on a non-default one.
func (c *Credentials) lookup(registry string) (string, authn.AuthConfig, bool) {
	for _, file := range c.files {
		for _, key := range []string{registry, strings.TrimSuffix(registry, ":443")} {
			if config, ok := file.registries[key]; ok {
				return file.path, config, true
			}
		}
	}
	return "", authn.AuthConfig{}, false
}

// Origin says where the credentials for a registry came from, so a
// refusal can name the file to go and fix.
func (c *Credentials) Origin(registry string) string {
	if path, _, ok := c.lookup(registry); ok {
		return path
	}
	if len(c.files) == 0 {
		return "the ambient docker configuration"
	}
	paths := make([]string, 0, len(c.files))
	for _, file := range c.files {
		paths = append(paths, file.path)
	}
	return fmt.Sprintf("no credentials for it in %s", strings.Join(paths, ", "))
}
