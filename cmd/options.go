package cmd

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/spf13/afero"
	"github.com/spf13/cobra"

	"github.com/openshift-eng/kit-ci/internal/config"
	"github.com/openshift-eng/kit-ci/internal/payload"
	"github.com/openshift-eng/kit-ci/internal/store"
)

// fileSystem is the real filesystem every command works against. The
// packages below take it as a dependency so their tests can hand them
// an in-memory one instead.
var fileSystem = afero.NewOsFs()

// The inputs every command shares: where tests come from, and how to
// reach the registries holding them.
var options struct {
	configFile     string
	release        string
	junitTestSuite string
	component      []string
	image          string
	binary         string
	path           string
	pullSecret     string
	noCache        bool
}

func bindSourceFlags(cmd *cobra.Command) {
	flags := cmd.PersistentFlags()
	flags.StringVar(&options.configFile, "config", "",
		"configuration file (default "+config.DefaultFile+" in the working directory, when it exists)")
	flags.StringVar(&options.release, "release", "", "release payload under test")
	flags.StringSliceVar(&options.component, "component", nil,
		"take tests from these release components only, comma-separated or repeated")
	flags.StringVar(&options.image, "image", "", "take tests from this image only")
	flags.StringVar(&options.binary, "binary", "", "take tests from this local test binary only")
	flags.StringVar(&options.path, "path", "", "path of the test binary inside the image, skipping the name convention")
	flags.StringVar(&options.pullSecret, "pull-secret", "",
		"pull secret for the registries holding the images (default $REGISTRY_AUTH_FILE, then the docker and podman configuration)")
	flags.BoolVar(&options.noCache, "no-cache", false, "extract into a temporary directory instead of the cache")
}

// loadRunConfig reads the configuration for a command that acts on
// the tests, and checks it describes a run that can be resolved.
func loadRunConfig() (*config.Config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// loadConfig reads the configuration and patches it with the command
// line. It is not validated: a command that only inspects a payload
// has no use for test sources.
func loadConfig() (*config.Config, error) {
	cfg, err := readConfig()
	if err != nil {
		return nil, err
	}
	if err := cfg.Apply(config.Overrides{
		Release:        options.release,
		JUnitTestSuite: options.junitTestSuite,
		Component:      options.component,
		Image:          options.image,
		Binary:         options.binary,
		Path:           options.path,
	}); err != nil {
		return nil, err
	}
	return cfg, nil
}

func readConfig() (*config.Config, error) {
	if options.configFile != "" {
		return config.Load(fileSystem, options.configFile)
	}
	cfg, err := config.Load(fileSystem, config.DefaultFile)
	if errors.Is(err, fs.ErrNotExist) {
		// Without a file every input comes from the command line.
		return &config.Config{Version: config.Version}, nil
	}
	return cfg, err
}

// newResolver builds the resolver that turns sources into local test
// binaries. The returned function releases the extraction directory,
// which only has anything to do when the cache is off.
func newResolver() (*payload.Resolver, func(), error) {
	registry, err := payload.NewRegistry(fileSystem, options.pullSecret)
	if err != nil {
		return nil, nil, err
	}

	dir, cleanup, err := extractionDir()
	if err != nil {
		return nil, nil, err
	}
	return &payload.Resolver{
		Fs:        fileSystem,
		Registry:  registry,
		Extractor: &payload.Cache{Fs: fileSystem, Dir: dir},
	}, cleanup, nil
}

func extractionDir() (string, func(), error) {
	if options.noCache {
		dir, err := afero.TempDir(fileSystem, "", "kit-ci-")
		if err != nil {
			return "", nil, err
		}
		return dir, func() { _ = fileSystem.RemoveAll(dir) }, nil
	}

	paths, err := store.DefaultPaths()
	if err != nil {
		return "", nil, fmt.Errorf("resolving the cache directory: %w", err)
	}
	if err := fileSystem.MkdirAll(paths.Cache(), 0o755); err != nil {
		return "", nil, fmt.Errorf("creating the cache directory: %w", err)
	}
	return paths.Cache(), func() {}, nil
}
