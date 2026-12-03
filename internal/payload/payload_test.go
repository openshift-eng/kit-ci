package payload

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// image builds an image whose layers hold the given files, in order,
// so a later layer replaces a file of an earlier one.
func image(t *testing.T, layers ...map[string]string) v1.Image {
	t.Helper()
	img := empty.Image
	for _, files := range layers {
		appended, err := mutate.AppendLayers(img, layer(t, files))
		require.NoError(t, err)
		img = appended
	}
	return img
}

// imageVerbatim builds an image whose files are stored exactly as
// given, so a test can put gzipped content under a plain name, or the
// other way round.
func imageVerbatim(t *testing.T, files map[string][]byte) v1.Image {
	t.Helper()
	plain := make(map[string]string, len(files))
	for name, content := range files {
		plain[name] = string(content)
	}
	img, err := mutate.AppendLayers(empty.Image, layerVerbatim(t, plain))
	require.NoError(t, err)
	return img
}

// layer stores a file gzipped when its name says so, which is how the
// payload ships test binaries.
func layer(t *testing.T, files map[string]string) v1.Layer {
	t.Helper()
	stored := make(map[string]string, len(files))
	for name, content := range files {
		if strings.HasSuffix(name, ".gz") {
			stored[name] = string(gzipped(t, []byte(content)))
			continue
		}
		stored[name] = content
	}
	return layerVerbatim(t, stored)
}

func layerVerbatim(t *testing.T, files map[string]string) v1.Layer {
	t.Helper()
	var buf bytes.Buffer
	archive := tar.NewWriter(&buf)

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		content := []byte(files[name])
		require.NoError(t, archive.WriteHeader(&tar.Header{
			Name:     name,
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(content)),
		}))
		_, err := archive.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, archive.Close())

	data := buf.Bytes()
	built, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	})
	require.NoError(t, err)
	return built
}

// countedLayer builds a layer that records whether anything ever read
// it, which is how a test tells a layer that was skipped from one that
// merely held nothing.
func countedLayer(t *testing.T, files map[string]string) counted {
	t.Helper()
	var n int32
	return counted{layer: countingLayer{Layer: layer(t, files), n: &n}, n: &n}
}

type counted struct {
	layer v1.Layer
	n     *int32
}

func (c counted) reads() int { return int(atomic.LoadInt32(c.n)) }

type countingLayer struct {
	v1.Layer
	n *int32
}

func (l countingLayer) Uncompressed() (io.ReadCloser, error) {
	atomic.AddInt32(l.n, 1)
	return l.Layer.Uncompressed()
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	_, err := writer.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

// extractor returns an extractor over an in-memory filesystem, and
// that filesystem, so a test can inspect and tamper with what was
// extracted.
func extractor() (*Cache, afero.Fs) {
	fs := afero.NewMemMapFs()
	return &Cache{Fs: fs, Dir: "/cache"}, fs
}

func read(t *testing.T, fs afero.Fs, path string) string {
	t.Helper()
	data, err := afero.ReadFile(fs, path)
	require.NoError(t, err)
	return string(data)
}

const referencesJSON = `{
  "kind": "ImageStream",
  "spec": {
    "tags": [
      {"name": "machine-config-operator", "from": {"name": "quay.io/ocp/release@sha256:aaa"}},
      {"name": "cluster-etcd-operator", "from": {"name": "quay.io/ocp/release@sha256:bbb"}},
      {"name": "broken", "from": {"name": ""}}
    ]
  }
}`

func TestReferences(t *testing.T) {
	img := image(t, map[string]string{
		"release-manifests/image-references":   referencesJSON,
		"release-manifests/0000_00_other.yaml": "kind: Namespace\n",
	})

	references, err := References(img)
	require.NoError(t, err)

	assert.Equal(t, map[string]string{
		"machine-config-operator": "quay.io/ocp/release@sha256:aaa",
		"cluster-etcd-operator":   "quay.io/ocp/release@sha256:bbb",
	}, references, "a tag without an image must be dropped")
}

func TestReferencesNotAPayload(t *testing.T) {
	img := image(t, map[string]string{"usr/bin/oc": "binary"})
	_, err := References(img)
	assert.ErrorContains(t, err, "release payload")
}

func TestComponent(t *testing.T) {
	references := map[string]string{"machine-config-operator": "quay.io/x@sha256:aaa"}

	ref, err := Component(references, "machine-config-operator")
	require.NoError(t, err)
	assert.Equal(t, "quay.io/x@sha256:aaa", ref)

	_, err = Component(references, "nope")
	assert.ErrorContains(t, err, `no component "nope"`)
}

func TestExtractByConvention(t *testing.T) {
	img := image(t, map[string]string{
		"usr/bin/machine-config-tests-ext.gz": "the test binary",
		"usr/bin/machine-config-operator":     "the operator",
		"usr/lib/golang/other-tests-ext.gz":   "not in a known directory",
	})
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "")
	require.NoError(t, err)
	require.Len(t, extracted, 1)

	assert.Equal(t, "machine-config-tests-ext", filepath.Base(extracted[0]), "the name loses its .gz")
	assert.Equal(t, "the test binary", read(t, fs, extracted[0]), "the content is decompressed")

	info, err := fs.Stat(extracted[0])
	require.NoError(t, err)
	assert.Equal(t, 0o755, int(info.Mode().Perm()), "the binary has to be runnable")
}

func TestExtractKeepsDirectoriesApart(t *testing.T) {
	img := image(t, map[string]string{
		"usr/bin/shared-tests-ext.gz": "from /usr/bin",
		"shared-tests-ext.gz":         "from the root",
	})
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "")
	require.NoError(t, err)
	require.Len(t, extracted, 2)

	contents := []string{read(t, fs, extracted[0]), read(t, fs, extracted[1])}
	sort.Strings(contents)
	assert.Equal(t, []string{"from /usr/bin", "from the root"}, contents,
		"two binaries of the same name must not collide")
}

func TestExtractExplicitPathIgnoresConvention(t *testing.T) {
	img := image(t, map[string]string{
		"opt/weird/place/binary":              "the real one",
		"usr/bin/machine-config-tests-ext.gz": "the conventional one",
	})
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "/opt/weird/place/binary")
	require.NoError(t, err)
	require.Len(t, extracted, 1)
	assert.Equal(t, "the real one", read(t, fs, extracted[0]))
}

// Whether to decompress follows the content, not the name: a .gz that
// is not compressed is copied out as it is, instead of failing on a
// gzip header that was never there.
func TestExtractPlainContentUnderACompressedName(t *testing.T) {
	img := imageVerbatim(t, map[string][]byte{
		"usr/bin/machine-config-tests-ext.gz": []byte("not compressed at all"),
	})
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "")
	require.NoError(t, err)
	assert.Equal(t, "not compressed at all", read(t, fs, extracted[0]))
}

// And the other way round: a declared path can point at a compressed
// file whose name does not say so.
func TestExtractCompressedContentUnderAPlainName(t *testing.T) {
	img := imageVerbatim(t, map[string][]byte{
		"opt/tests/runner": gzipped(t, []byte("the real binary")),
	})
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "/opt/tests/runner")
	require.NoError(t, err)
	assert.Equal(t, "the real binary", read(t, fs, extracted[0]))
}

func TestExtractLaterLayerWins(t *testing.T) {
	img := image(t,
		map[string]string{"usr/bin/machine-config-tests-ext.gz": "the old build"},
		map[string]string{"usr/bin/machine-config-tests-ext.gz": "the new build"},
	)
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "")
	require.NoError(t, err)
	require.Len(t, extracted, 1)
	assert.Equal(t, "the new build", read(t, fs, extracted[0]))
}

// A layer that deletes a binary hides it, even though the layer that
// installed it is still down there.
func TestExtractHonoursDeletions(t *testing.T) {
	img := image(t,
		map[string]string{"usr/bin/machine-config-tests-ext.gz": "the removed build"},
		map[string]string{"usr/bin/.wh.machine-config-tests-ext.gz": ""},
	)
	extractor, _ := extractor()

	_, err := extractor.Extract(img, "")
	assert.Error(t, err, "a binary a later layer deleted must stay deleted")
}

func TestExtractHonoursEmptiedDirectories(t *testing.T) {
	img := image(t,
		map[string]string{"usr/bin/machine-config-tests-ext.gz": "the removed build"},
		map[string]string{"usr/bin/.wh..wh..opq": ""},
	)
	extractor, _ := extractor()

	_, err := extractor.Extract(img, "")
	assert.Error(t, err, "a directory a later layer emptied must stay empty")
}

// Reading stops at the topmost layer that answers, so the layers below
// are never fetched. On a payload component those are the base
// operating system, several times the size of what is being looked for.
func TestExtractStopsAtTheFirstLayerThatAnswers(t *testing.T) {
	bottom := countedLayer(t, map[string]string{"usr/bin/old-tests-ext.gz": "an older build"})
	img, err := mutate.AppendLayers(empty.Image,
		bottom.layer,
		layer(t, map[string]string{"usr/bin/machine-config-tests-ext.gz": "the build in use"}),
	)
	require.NoError(t, err)
	extractor, fs := extractor()

	extracted, err := extractor.Extract(img, "")
	require.NoError(t, err)
	require.Len(t, extracted, 1)
	assert.Equal(t, "the build in use", read(t, fs, extracted[0]))
	assert.Zero(t, bottom.reads(), "the layers below the answer must be left alone")
}

func TestExtractErrors(t *testing.T) {
	img := image(t, map[string]string{"usr/bin/machine-config-operator": "the operator"})
	extractor, _ := extractor()

	_, err := extractor.Extract(img, "")
	require.Error(t, err)
	for _, want := range []string{"/usr/bin", "-ext", "path"} {
		assert.ErrorContains(t, err, want, "the error has to say what was looked for and how to override it")
	}

	_, err = extractor.Extract(img, "/usr/bin/nope")
	assert.ErrorContains(t, err, "/usr/bin/nope")
}

func TestExtractCachesByDigest(t *testing.T) {
	img := image(t, map[string]string{"usr/bin/machine-config-tests-ext.gz": "the test binary"})
	extractor, fs := extractor()

	first, err := extractor.Extract(img, "")
	require.NoError(t, err)
	// Rewriting the cached binary proves whether the second call
	// extracts again or trusts what it already has.
	require.NoError(t, afero.WriteFile(fs, first[0], []byte("from the cache"), 0o755))

	second, err := extractor.Extract(img, "")
	require.NoError(t, err)
	require.Equal(t, first, second)
	assert.Equal(t, "from the cache", read(t, fs, second[0]))
}

func TestExtractRedoesIncompleteCache(t *testing.T) {
	img := image(t, map[string]string{"usr/bin/machine-config-tests-ext.gz": "the test binary"})
	extractor, fs := extractor()

	first, err := extractor.Extract(img, "")
	require.NoError(t, err)
	require.NoError(t, fs.Remove(first[0]))

	second, err := extractor.Extract(img, "")
	require.NoError(t, err)
	assert.Equal(t, "the test binary", read(t, fs, second[0]))
}

func TestExtractNeedsSomewhereToWrite(t *testing.T) {
	img := image(t, map[string]string{"usr/bin/machine-config-tests-ext.gz": "x"})

	_, err := (&Cache{Fs: afero.NewMemMapFs()}).Extract(img, "")
	assert.ErrorContains(t, err, "directory")

	_, err = (&Cache{Dir: "/cache"}).Extract(img, "")
	assert.ErrorContains(t, err, "filesystem")
}
