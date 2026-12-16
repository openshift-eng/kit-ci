package config

import (
	"io/fs"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	memory := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(memory, "kit-ci.yaml",
		[]byte("version: v1\nsources:\n  - binary: ./x\n"), 0o644))

	cfg, err := Load(memory, "kit-ci.yaml")
	require.NoError(t, err)
	require.Len(t, cfg.Sources, 1)
	assert.Equal(t, "./x", cfg.Sources[0].Binary)
}

// A missing file is how the commands tell "no configuration" from a
// broken one, so the error has to stay recognisable.
func TestLoadMissingIsNotExist(t *testing.T) {
	_, err := Load(afero.NewMemMapFs(), "kit-ci.yaml")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestParseFull(t *testing.T) {
	cfg, err := Parse([]byte(`
version: v1
release: quay.io/openshift-release-dev/ocp-release:4.20.0-x86_64
junitTestSuite: openshift-tests
sources:
  - component: machine-config-operator
  - component: cluster-version-operator
    path: /usr/bin/cluster-version-operator-tests.gz
  - image: quay.io/mco/machine-config-operator:pr-123
  - binary: ./bin/machine-config-tests-ext
`))
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())

	require.Len(t, cfg.Sources, 4)
	assert.Equal(t, "/usr/bin/cluster-version-operator-tests.gz", cfg.Sources[1].Path)
	assert.Equal(t, "quay.io/mco/machine-config-operator:pr-123", cfg.Sources[2].Name())
	assert.Equal(t, "openshift-tests", cfg.JUnitTestSuite)
}

func TestParseErrors(t *testing.T) {
	cases := map[string]struct {
		yaml string
		want string
	}{
		"empty":            {"", "empty"},
		"no version":       {"sources:\n  - binary: ./x\n", "no version"},
		"wrong version":    {"version: v2\nsources: []\n", "unsupported configuration version"},
		"unknown field":    {"version: v1\nreleases: foo\n", "field releases not found"},
		"unknown in table": {"version: v1\nsources:\n  - componentt: mco\n", "field componentt not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestValidateErrors(t *testing.T) {
	cases := map[string]struct {
		cfg  Config
		want string
	}{
		"no sources": {
			Config{Version: Version},
			"no test sources",
		},
		"empty source": {
			Config{Version: Version, Sources: []Source{{}}},
			"needs one of component, image or binary",
		},
		"two selectors": {
			Config{Version: Version, Sources: []Source{{Component: "mco", Image: "quay.io/x:y"}}},
			"expected exactly one",
		},
		"path on local binary": {
			Config{Version: Version, Sources: []Source{{Binary: "./x", Path: "/usr/bin/y"}}},
			"path applies to an image",
		},
		"component without release": {
			Config{Version: Version, Sources: []Source{{Component: "mco"}}},
			"needs a release payload",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, tc.cfg.Validate(), tc.want)
		})
	}
}

func TestApplyReplacesSources(t *testing.T) {
	cfg := &Config{
		Version: Version,
		Release: "quay.io/old:1",
		Sources: []Source{{Component: "mco"}, {Component: "cvo"}},
	}
	require.NoError(t, cfg.Apply(Overrides{Release: "quay.io/new:2", Component: []string{"etcd"}}))

	assert.Equal(t, "quay.io/new:2", cfg.Release)
	assert.Equal(t, []Source{{Component: "etcd"}}, cfg.Sources,
		"a selector on the command line replaces the configured sources")
}

// Several components are one source each, in the order they were given,
// and a path declared next to a single component still applies to it.
func TestApplySeveralComponents(t *testing.T) {
	cfg := &Config{Version: Version, Release: "quay.io/new:2", Sources: []Source{{Binary: "./x"}}}
	require.NoError(t, cfg.Apply(Overrides{
		Release:   "quay.io/new:3",
		Component: []string{"mco", "cvo", "etcd"},
	}))
	assert.Equal(t, "quay.io/new:3", cfg.Release)
	assert.Equal(t, []Source{{Component: "mco"}, {Component: "cvo"}, {Component: "etcd"}}, cfg.Sources)

	cfg = &Config{Version: Version}
	require.NoError(t, cfg.Apply(Overrides{
		Component: []string{"mco"},
		Path:      "/usr/bin/machine-config-tests-ext.gz",
	}))
	assert.Equal(t, []Source{{Component: "mco", Path: "/usr/bin/machine-config-tests-ext.gz"}}, cfg.Sources)
}

// The test suite name of the reports: the command line over the file,
// and the default when neither says one.
func TestApplyTheJUnitTestSuite(t *testing.T) {
	cases := map[string]struct {
		file, flag, want string
	}{
		"default":        {"", "", DefaultJUnitTestSuite},
		"file":           {"from-file", "", "from-file"},
		"flag":           {"", "from-flag", "from-flag"},
		"flag over file": {"from-file", "from-flag", "from-flag"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := &Config{Version: Version, JUnitTestSuite: tc.file}
			require.NoError(t, cfg.Apply(Overrides{JUnitTestSuite: tc.flag}))
			assert.Equal(t, tc.want, cfg.JUnitTestSuite)
		})
	}
}

func TestApplyKeepsSourcesWithoutSelector(t *testing.T) {
	cfg := &Config{Version: Version, Sources: []Source{{Component: "mco"}}}
	require.NoError(t, cfg.Apply(Overrides{Release: "quay.io/new:2"}))
	assert.Equal(t, []Source{{Component: "mco"}}, cfg.Sources)
}

func TestApplyErrors(t *testing.T) {
	cases := map[string]struct {
		overrides Overrides
		want      string
	}{
		"two selectors":                  {Overrides{Component: []string{"mco"}, Binary: "./x"}, "mutually exclusive"},
		"orphan path":                    {Overrides{Path: "/usr/bin/x"}, "--path needs"},
		"path across several components": {Overrides{Component: []string{"mco", "cvo"}, Path: "/usr/bin/x"}, "--path needs exactly one"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := &Config{Version: Version}
			assert.ErrorContains(t, cfg.Apply(tc.overrides), tc.want)
		})
	}
}
