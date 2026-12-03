package payload

import (
	"archive/tar"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/spf13/afero"
)

// remoteRegistry reads images over the registry API, fetching only
// what it is asked for: manifests up front, layers when a file is
// actually extracted from them.
type remoteRegistry struct {
	keychain authn.Keychain
	platform v1.Platform
}

// NewRegistry returns a Registry reading from real container
// registries, with the first credentials it finds: the given pull
// secret, then $REGISTRY_AUTH_FILE, then the docker configuration.
func NewRegistry(fs afero.Fs, pullSecret string) (Registry, error) {
	if pullSecret == "" {
		pullSecret = os.Getenv("REGISTRY_AUTH_FILE")
	}
	var keychain authn.Keychain = authn.DefaultKeychain
	if pullSecret != "" {
		data, err := afero.ReadFile(fs, pullSecret)
		if err != nil {
			return nil, fmt.Errorf("reading pull secret: %w", err)
		}
		keychain, err = keychainFromData(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pullSecret, err)
		}
	}
	return &remoteRegistry{
		keychain: keychain,
		// Payloads are multi-architecture, and the binaries taken out
		// of them run here, on the machine driving the tests, not on
		// the cluster under test. The host architecture is the one
		// that matters.
		platform: v1.Platform{OS: "linux", Architecture: runtime.GOARCH},
	}, nil
}

// Image resolves a reference to the image for this host's platform.
func (p *remoteRegistry) Image(ctx context.Context, ref string) (v1.Image, error) {
	parsed, err := name.ParseReference(ref)
	if err != nil {
		return nil, fmt.Errorf("parsing reference %q: %w", ref, err)
	}
	img, err := remote.Image(parsed,
		remote.WithContext(ctx),
		remote.WithAuthFromKeychain(p.keychain),
		remote.WithPlatform(p.platform),
	)
	if err != nil {
		return nil, fmt.Errorf("resolving %q: %w", ref, err)
	}
	return img, nil
}

// keychainFromData builds a keychain from the contents of a
// docker-config pull secret.
func keychainFromData(data []byte) (authn.Keychain, error) {
	var cfg struct {
		Auths map[string]authn.AuthConfig `json:"auths"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing pull secret: %w", err)
	}
	return &staticKeychain{auths: cfg.Auths}, nil
}

type staticKeychain struct {
	auths map[string]authn.AuthConfig
}

func (k *staticKeychain) Resolve(res authn.Resource) (authn.Authenticator, error) {
	if cfg, ok := k.auths[res.RegistryStr()]; ok {
		return authn.FromConfig(cfg), nil
	}
	return authn.Anonymous, nil
}

// findFiles calls visit for the files of img that match, reading the
// image one layer at a time from the top down and stopping as soon as
// a layer has answered. What a layer adds replaces whatever is below
// it, so the topmost layer holding a match is the one that counts —
// and the layers under it never have to be downloaded at all. For a
// payload component that is the difference between fetching the layer
// its build added and fetching the base operating system with it.
//
// visit returns true to stop immediately, which is what a search for
// one known path does once it has found it.
func findFiles(img v1.Image, match func(file string) bool, visit func(file string, content io.Reader) (bool, error)) error {
	layers, err := img.Layers()
	if err != nil {
		return fmt.Errorf("reading image layers: %w", err)
	}

	hidden := newWhiteouts()
	for i := len(layers) - 1; i >= 0; i-- {
		matched, stopped, err := scanLayer(layers[i], hidden, match, visit)
		if err != nil {
			return err
		}
		if stopped || matched {
			return nil
		}
	}
	return nil
}

// scanLayer reads one layer, reporting whether it answered the search
// and whether the visitor asked to stop.
func scanLayer(layer v1.Layer, hidden *whiteouts, match func(string) bool, visit func(string, io.Reader) (bool, error)) (matched, stopped bool, err error) {
	reader, err := layer.Uncompressed()
	if err != nil {
		return false, false, fmt.Errorf("reading layer: %w", err)
	}
	defer func() { _ = reader.Close() }()

	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return matched, false, nil
		}
		if err != nil {
			return matched, false, fmt.Errorf("reading image contents: %w", err)
		}

		file := normalize(header.Name)
		if file == "" {
			continue
		}
		if hidden.record(file) {
			continue
		}
		if header.Typeflag != tar.TypeReg || hidden.covers(file) || !match(file) {
			continue
		}

		stop, err := visit(file, archive)
		if err != nil {
			return matched, true, err
		}
		matched = true
		if stop {
			return matched, true, nil
		}
	}
}

// readFile returns the contents of one file of the image.
func readFile(img v1.Image, want string) ([]byte, error) {
	want = normalize(want)
	var data []byte
	err := findFiles(img,
		func(file string) bool { return file == want },
		func(_ string, content io.Reader) (bool, error) {
			read, err := io.ReadAll(content)
			if err != nil {
				return true, fmt.Errorf("reading %s: %w", want, err)
			}
			data = read
			return true, nil
		})
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("the image carries no %s", want)
	}
	return data, nil
}
