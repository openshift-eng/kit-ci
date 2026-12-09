package payload

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/config"
)

// registry serves images built in memory and records what was asked
// for, so a test can tell a payload lookup from a direct one.
type registry struct {
	images map[string]v1.Image
	asked  []string
}

func (r *registry) Image(_ context.Context, ref string) (v1.Image, error) {
	r.asked = append(r.asked, ref)
	img, ok := r.images[ref]
	if !ok {
		return nil, fmt.Errorf("no image %s", ref)
	}
	return img, nil
}

func (r *registry) timesAsked(ref string) int {
	count := 0
	for _, asked := range r.asked {
		if asked == ref {
			count++
		}
	}
	return count
}

// releaseImage builds a payload image whose references point at the
// given components.
func releaseImage(t *testing.T, components map[string]string) v1.Image {
	t.Helper()
	names := make([]string, 0, len(components))
	for name := range components {
		names = append(names, name)
	}
	sort.Strings(names)

	tags := make([]string, 0, len(components))
	for _, name := range names {
		tags = append(tags, fmt.Sprintf(`{"name": %q, "from": {"name": %q}}`, name, components[name]))
	}
	// The path is pinned literally on purpose: it is the contract
	// with the payload image, and borrowing the implementation's
	// constant would let a change to it pass unnoticed.
	return image(t, map[string]string{
		"release-manifests/image-references": fmt.Sprintf(`{"spec": {"tags": [%s]}}`, strings.Join(tags, ",")),
	})
}

// resolver wires a resolver over the given registry, with a real cache
// on an in-memory filesystem.
func resolver(reg *registry) (*Resolver, afero.Fs) {
	fs := afero.NewMemMapFs()
	return &Resolver{
		Fs:        fs,
		Registry:  reg,
		Extractor: &Cache{Fs: fs, Dir: "/cache"},
	}, fs
}

const releaseRef = "quay.io/openshift-release-dev/ocp-release:4.20.0-x86_64"

func TestResolveComponent(t *testing.T) {
	const mcoRef = "quay.io/ocp/art-dev@sha256:aaa"
	reg := &registry{images: map[string]v1.Image{
		releaseRef: releaseImage(t, map[string]string{"machine-config-operator": mcoRef}),
		mcoRef: image(t, map[string]string{
			"usr/bin/machine-config-tests-ext.gz": "the mco tests",
		}),
	}}
	resolver, fs := resolver(reg)

	binaries, err := resolver.Resolve(context.Background(), releaseRef,
		[]config.Source{{Component: "machine-config-operator"}})
	require.NoError(t, err)
	require.Len(t, binaries, 1)

	assert.Equal(t, "machine-config-operator", binaries[0].Source)
	assert.Equal(t, "the mco tests", read(t, fs, binaries[0].Path))
}

// Several components share one reading of the payload: it is the
// largest image of a run and nothing in it changes between lookups.
func TestResolveReadsTheReleaseOnce(t *testing.T) {
	const mcoRef, cvoRef = "quay.io/ocp/art-dev@sha256:aaa", "quay.io/ocp/art-dev@sha256:bbb"
	reg := &registry{images: map[string]v1.Image{
		releaseRef: releaseImage(t, map[string]string{
			"machine-config-operator":  mcoRef,
			"cluster-version-operator": cvoRef,
		}),
		mcoRef: image(t, map[string]string{"usr/bin/machine-config-tests-ext.gz": "mco"}),
		cvoRef: image(t, map[string]string{"usr/bin/cluster-version-operator-tests.gz": "cvo"}),
	}}
	resolver, _ := resolver(reg)

	binaries, err := resolver.Resolve(context.Background(), releaseRef, []config.Source{
		{Component: "machine-config-operator"},
		{Component: "cluster-version-operator"},
	})
	require.NoError(t, err)
	require.Len(t, binaries, 2)
	assert.Equal(t, 1, reg.timesAsked(releaseRef), "the payload must be read once for the whole run")
}

// An image source is what a pull request job has at hand: there is no
// payload to consult, and kit-ci must not ask for one.
func TestResolveImageNeedsNoRelease(t *testing.T) {
	const imageRef = "quay.io/mco/machine-config-operator:pr-123"
	reg := &registry{images: map[string]v1.Image{
		imageRef: image(t, map[string]string{"usr/bin/machine-config-tests-ext.gz": "from the pr"}),
	}}
	resolver, fs := resolver(reg)

	binaries, err := resolver.Resolve(context.Background(), "", []config.Source{{Image: imageRef}})
	require.NoError(t, err)
	require.Len(t, binaries, 1)

	assert.Equal(t, "from the pr", read(t, fs, binaries[0].Path))
	assert.Zero(t, reg.timesAsked(releaseRef), "an image source must not reach for a payload")
}

func TestResolvePathOverridesTheConvention(t *testing.T) {
	const imageRef = "quay.io/mco/machine-config-operator:pr-123"
	reg := &registry{images: map[string]v1.Image{
		imageRef: image(t, map[string]string{
			"opt/tests/runner":                    "the declared one",
			"usr/bin/machine-config-tests-ext.gz": "the conventional one",
		}),
	}}
	resolver, fs := resolver(reg)

	binaries, err := resolver.Resolve(context.Background(), "",
		[]config.Source{{Image: imageRef, Path: "/opt/tests/runner"}})
	require.NoError(t, err)
	require.Len(t, binaries, 1)
	assert.Equal(t, "the declared one", read(t, fs, binaries[0].Path))
}

func TestResolveUnknownComponent(t *testing.T) {
	reg := &registry{images: map[string]v1.Image{
		releaseRef: releaseImage(t, map[string]string{"machine-config-operator": "quay.io/x@sha256:aaa"}),
	}}
	resolver, _ := resolver(reg)

	_, err := resolver.Resolve(context.Background(), releaseRef, []config.Source{{Component: "nope"}})
	assert.ErrorContains(t, err, `no component "nope"`)
}

// A component whose image ships no test binary is a configuration
// mistake, and the error has to say which component and which image.
func TestResolveComponentWithoutTests(t *testing.T) {
	const mcoRef = "quay.io/ocp/art-dev@sha256:aaa"
	reg := &registry{images: map[string]v1.Image{
		releaseRef: releaseImage(t, map[string]string{"machine-config-operator": mcoRef}),
		mcoRef:     image(t, map[string]string{"usr/bin/machine-config-operator": "just the operator"}),
	}}
	resolver, _ := resolver(reg)

	_, err := resolver.Resolve(context.Background(), releaseRef,
		[]config.Source{{Component: "machine-config-operator"}})
	require.Error(t, err)
	for _, want := range []string{"machine-config-operator", mcoRef, "no test binary"} {
		assert.ErrorContains(t, err, want)
	}
}

// Resolving a component without a release is caught here, in the
// resolver's own words, rather than reaching a registry with an empty
// reference. The configuration has its own rule for the same mistake;
// this one holds for callers that never went through a file.
func TestResolveComponentWithoutRelease(t *testing.T) {
	reg := &registry{}
	resolver, _ := resolver(reg)

	_, err := resolver.Resolve(context.Background(), "",
		[]config.Source{{Component: "machine-config-operator"}})
	assert.ErrorContains(t, err, "needs a release payload")
	assert.Empty(t, reg.asked, "nothing should have been asked of the registry")
}

func TestResolveLocalBinary(t *testing.T) {
	memory := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(memory, "/build/machine-config-tests-ext", []byte("binary"), 0o755))
	resolver := &Resolver{Fs: memory}

	binaries, err := resolver.Resolve(context.Background(), "",
		[]config.Source{{Binary: "/build/machine-config-tests-ext"}})
	require.NoError(t, err)

	assert.Equal(t, []Binary{{
		Source: "/build/machine-config-tests-ext",
		Path:   "/build/machine-config-tests-ext",
	}}, binaries)
}

func TestResolveLocalBinaryErrors(t *testing.T) {
	memory := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(memory, "/build/not-executable", []byte("binary"), 0o644))
	require.NoError(t, memory.MkdirAll("/build/a-directory", 0o755))
	resolver := &Resolver{Fs: memory}

	cases := map[string]struct {
		binary string
		want   string
	}{
		"not executable": {"/build/not-executable", "not executable"},
		"a directory":    {"/build/a-directory", "not a regular file"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := resolver.Resolve(context.Background(), "", []config.Source{{Binary: tc.binary}})
			assert.ErrorContains(t, err, tc.want)
		})
	}

	t.Run("missing", func(t *testing.T) {
		_, err := resolver.Resolve(context.Background(), "", []config.Source{{Binary: "/build/nope"}})
		assert.ErrorIs(t, err, fs.ErrNotExist)
	})
}
