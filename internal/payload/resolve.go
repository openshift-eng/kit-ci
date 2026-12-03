package payload

import (
	"context"
	"fmt"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/spf13/afero"

	"github.com/openshift-eng/kit-ci/internal/config"
)

// Registry hands out the images a run reads.
type Registry interface {
	// Image resolves a reference to the image for this host's
	// platform.
	Image(ctx context.Context, ref string) (v1.Image, error)
}

// Extractor takes the test binaries out of an image and returns their
// local paths, ready to run. An empty file locates them by
// convention; otherwise it is the exact path inside the image.
type Extractor interface {
	Extract(img v1.Image, file string) ([]string, error)
}

// Binary is a test binary ready to run, and the source it came from.
type Binary struct {
	// Source names the source it came from, for diagnostics.
	Source string
	// Path is the local, executable binary.
	Path string
}

// Resolver turns configured sources into local test binaries, which
// is all the rest of kit-ci needs to know about where tests come from.
type Resolver struct {
	// Fs is where local test binaries are looked up.
	Fs        afero.Fs
	Registry  Registry
	Extractor Extractor
}

// Resolve returns the test binaries of every source. The release
// payload is read once, and only if a source names a component. The
// configuration is expected to have been validated already.
func (r *Resolver) Resolve(ctx context.Context, release string, sources []config.Source) ([]Binary, error) {
	var references map[string]string
	var binaries []Binary
	for _, source := range sources {
		switch {
		case source.Binary != "":
			if err := executable(r.Fs, source.Binary); err != nil {
				return nil, err
			}
			binaries = append(binaries, Binary{Source: source.Name(), Path: source.Binary})

		case source.Image != "":
			found, err := r.fromImage(ctx, source.Image, source.Path)
			if err != nil {
				return nil, fmt.Errorf("source %s: %w", source.Name(), err)
			}
			binaries = append(binaries, named(source.Name(), found)...)

		default:
			if references == nil {
				if release == "" {
					return nil, fmt.Errorf("component %s needs a release payload to be resolved against", source.Component)
				}
				loaded, err := r.References(ctx, release)
				if err != nil {
					return nil, err
				}
				references = loaded
			}
			ref, err := Component(references, source.Component)
			if err != nil {
				return nil, err
			}
			found, err := r.fromImage(ctx, ref, source.Path)
			if err != nil {
				return nil, fmt.Errorf("component %s (%s): %w", source.Component, ref, err)
			}
			binaries = append(binaries, named(source.Name(), found)...)
		}
	}
	return binaries, nil
}

// References reads the component image map of a release payload.
func (r *Resolver) References(ctx context.Context, release string) (map[string]string, error) {
	img, err := r.Registry.Image(ctx, release)
	if err != nil {
		return nil, err
	}
	references, err := References(img)
	if err != nil {
		return nil, fmt.Errorf("release %s: %w", release, err)
	}
	return references, nil
}

func (r *Resolver) fromImage(ctx context.Context, ref, path string) ([]string, error) {
	img, err := r.Registry.Image(ctx, ref)
	if err != nil {
		return nil, err
	}
	return r.Extractor.Extract(img, path)
}

func named(source string, paths []string) []Binary {
	binaries := make([]Binary, 0, len(paths))
	for _, path := range paths {
		binaries = append(binaries, Binary{Source: source, Path: path})
	}
	return binaries
}

// executable reports whether a local test binary can be run as it is.
// A gzipped artifact is a common mistake worth naming.
func executable(fs afero.Fs, path string) error {
	info, err := fs.Stat(path)
	if err != nil {
		return fmt.Errorf("test binary %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("test binary %s is not a regular file", path)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("test binary %s is not executable", path)
	}
	return nil
}
