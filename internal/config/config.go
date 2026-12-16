// Package config reads kit-ci's configuration file: the release under
// test, where its tests come from, and the suites a run can choose
// from. Command line flags are applied over the file, so a job can
// reuse a committed configuration against a fresh payload.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/afero"
	"go.yaml.in/yaml/v3"
)

// Version is the only configuration version understood today.
const Version = "v1"

// DefaultFile is the file kit-ci reads when no path is given.
const DefaultFile = "kit-ci.yaml"

// DefaultJUnitTestSuite is the test suite name of the jUnit reports
// when none is configured.
const DefaultJUnitTestSuite = "openshift-integration"

// Config is a kit-ci configuration file.
type Config struct {
	Version string `yaml:"version"`
	// Release is the payload image components are resolved against.
	// Sources that name a component need it; the others ignore it.
	Release string `yaml:"release,omitempty"`
	// JUnitTestSuite is the test suite name of the jUnit reports.
	JUnitTestSuite string `yaml:"junitTestSuite,omitempty"`
	// Sources are the places tests come from. The list is explicit on
	// purpose: only what it names is read, and the release itself is
	// never combed for tests.
	Sources []Source `yaml:"sources"`
}

// Source is one place tests come from. Exactly one of Component,
// Image or Binary selects it.
type Source struct {
	// Component is a release payload component, named as its tag in
	// the payload's image references.
	Component string `yaml:"component,omitempty"`
	// Image is a container image holding a test binary, used directly
	// without consulting a payload.
	Image string `yaml:"image,omitempty"`
	// Binary is a test binary already on the local filesystem.
	Binary string `yaml:"binary,omitempty"`
	// Path is where the test binary lives inside the image. It is
	// optional: without it kit-ci locates the binary by convention.
	// It does not apply to a local Binary.
	Path string `yaml:"path,omitempty"`
}

// Name identifies the source in diagnostics.
func (s Source) Name() string {
	switch {
	case s.Component != "":
		return s.Component
	case s.Image != "":
		return s.Image
	default:
		return s.Binary
	}
}

// Load reads and validates the configuration at path.
func Load(fs afero.Fs, path string) (*Config, error) {
	data, err := afero.ReadFile(fs, path)
	if err != nil {
		return nil, fmt.Errorf("reading configuration: %w", err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes a configuration. Unknown fields are an error: a typo
// in a configuration must not silently drop a test source.
func Parse(data []byte) (*Config, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("configuration is empty")
		}
		return nil, fmt.Errorf("parsing configuration: %w", err)
	}
	if cfg.Version == "" {
		return nil, errors.New("configuration has no version, expected version: " + Version)
	}
	if cfg.Version != Version {
		return nil, fmt.Errorf("unsupported configuration version %q, expected %q", cfg.Version, Version)
	}
	return &cfg, nil
}

// Overrides are the command line values that patch a configuration.
// A source selector replaces the configured sources entirely, so a job
// can aim a committed configuration at a selection of components.
type Overrides struct {
	Release        string
	JUnitTestSuite string
	Component      []string
	Image          string
	Binary         string
	Path           string
}

// Apply patches the configuration with the command line values, and
// defaults what neither says.
func (c *Config) Apply(o Overrides) error {
	if o.Release != "" {
		c.Release = o.Release
	}
	if o.JUnitTestSuite != "" {
		c.JUnitTestSuite = o.JUnitTestSuite
	}
	if c.JUnitTestSuite == "" {
		c.JUnitTestSuite = DefaultJUnitTestSuite
	}

	var selected int
	if len(o.Component) > 0 {
		selected++
	}
	if o.Image != "" {
		selected++
	}
	if o.Binary != "" {
		selected++
	}
	switch {
	case selected > 1:
		return errors.New("--component, --image and --binary are mutually exclusive")
	case len(o.Component) > 1 && o.Path != "":
		return errors.New("--path needs exactly one --component")
	case len(o.Component) > 0:
		c.Sources = make([]Source, 0, len(o.Component))
		for _, component := range o.Component {
			c.Sources = append(c.Sources, Source{Component: component, Path: o.Path})
		}
	case o.Image != "":
		c.Sources = []Source{{Image: o.Image, Path: o.Path}}
	case o.Binary != "":
		c.Sources = []Source{{Binary: o.Binary, Path: o.Path}}
	case o.Path != "":
		return errors.New("--path needs --component or --image")
	}
	return nil
}

// Validate reports whether the configuration describes a run that can
// be resolved.
func (c *Config) Validate() error {
	if len(c.Sources) == 0 {
		return errors.New("no test sources: declare them under sources, or pass --component, --image or --binary")
	}
	for i, source := range c.Sources {
		if err := source.validate(); err != nil {
			return fmt.Errorf("sources[%d]: %w", i, err)
		}
		if source.Component != "" && c.Release == "" {
			return fmt.Errorf("sources[%d]: component %q needs a release payload, set release or pass --release",
				i, source.Component)
		}
	}
	return nil
}

func (s Source) validate() error {
	var selected []string
	if s.Component != "" {
		selected = append(selected, "component")
	}
	if s.Image != "" {
		selected = append(selected, "image")
	}
	if s.Binary != "" {
		selected = append(selected, "binary")
	}
	switch len(selected) {
	case 0:
		return errors.New("needs one of component, image or binary")
	case 1:
	default:
		return fmt.Errorf("has %v, expected exactly one of component, image or binary", selected)
	}
	if s.Path != "" && s.Binary != "" {
		return errors.New("path applies to an image, not to a local binary")
	}
	return nil
}
