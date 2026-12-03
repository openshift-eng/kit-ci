package ote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/payload"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

// Discovered is everything the extensions of a run advertise.
type Discovered struct {
	Extensions []*Extension
	Tests      []model.Test
}

// Discover asks every binary what it is and what it advertises. Each
// one is asked to identify itself first: locating a binary by name is
// a guess, and this is where the guess is confirmed.
func Discover(ctx context.Context, run Runner, binaries []payload.Binary) (*Discovered, error) {
	found := &Discovered{}
	seen := make(map[string]string)

	for _, binary := range binaries {
		extension, err := Info(ctx, run, binary)
		if err != nil {
			return nil, err
		}
		tests, err := List(ctx, run, extension)
		if err != nil {
			return nil, err
		}
		for _, test := range tests {
			if other, repeated := seen[test.Name]; repeated {
				return nil, fmt.Errorf("%s and %s both advertise the test %q",
					other, extension.Component, test.Name)
			}
			seen[test.Name] = extension.Component.String()
		}

		found.Extensions = append(found.Extensions, extension)
		found.Tests = append(found.Tests, tests...)
	}
	return found, nil
}

// Declaration is this extension's suites, ready for a catalogue: the
// extension names itself, because nobody else knows what to call it.
func (e *Extension) Declaration() suites.Declaration {
	return suites.Declaration{
		By:     "the extension " + e.Component.String(),
		Suites: e.Suites,
	}
}

// Info asks a binary to identify itself, which is also how kit-ci
// tells an extension from any other file it may have picked up.
func Info(ctx context.Context, run Runner, binary payload.Binary) (*Extension, error) {
	stdout, err := run.Run(ctx, binary.Path, "info")
	if err != nil {
		return nil, fmt.Errorf("%s does not answer as a test extension: %w", binary.Source, err)
	}

	var identity identity
	if err := decode(stdout, &identity); err != nil {
		return nil, fmt.Errorf("%s does not identify itself as a test extension: %w", binary.Source, err)
	}
	if identity.Component.Name == "" {
		return nil, fmt.Errorf("%s reports no component, so it is not a test extension", binary.Source)
	}

	component := Component{
		Product: identity.Component.Product,
		Kind:    identity.Component.Kind,
		Name:    identity.Component.Name,
	}
	return &Extension{
		Binary:     binary.Path,
		Source:     binary.Source,
		APIVersion: identity.APIVersion,
		Component:  component,
		Suites:     declaredSuites(identity.Suites, component),
	}, nil
}

// declaredSuites reads the suites an extension declares into the
// catalogue's own type.
func declaredSuites(declared []wireSuite, component Component) []suites.Suite {
	read := make([]suites.Suite, 0, len(declared))
	for _, suite := range declared {
		read = append(read, suites.Suite{
			Name:        suite.Name,
			Description: suite.Description,
			Parents:     suite.Parents,
			Qualifiers:  suite.Qualifiers,
			Parallelism: suite.Parallelism,
			TestTimeout: suite.TestTimeout,
		})
	}
	return read
}

// List asks an extension for the tests it advertises.
func List(ctx context.Context, run Runner, extension *Extension) ([]model.Test, error) {
	stdout, err := run.Run(ctx, extension.Binary, "list", "-o", "jsonl")
	if err != nil {
		return nil, fmt.Errorf("listing the tests of %s: %w", extension.Component, err)
	}

	var tests []model.Test
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		// Extensions log to standard output before they answer, so
		// anything that is not a JSON object is somebody talking.
		if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			continue
		}
		var spec spec
		if err := json.Unmarshal(line, &spec); err != nil {
			return nil, fmt.Errorf("reading a test of %s: %w", extension.Component, err)
		}
		if spec.Name == "" {
			continue
		}
		test, err := spec.test(extension)
		if err != nil {
			return nil, err
		}
		tests = append(tests, test)
	}

	if len(tests) == 0 {
		return nil, fmt.Errorf("%s advertises no tests", extension.Component)
	}
	return tests, nil
}

func (s spec) test(extension *Extension) (model.Test, error) {
	source := s.Source
	if source == "" {
		source = extension.Component.String()
	}
	test := model.Test{
		Name:          s.Name,
		OriginalName:  s.OriginalName,
		Source:        source,
		Labels:        s.Labels,
		Tags:          s.Tags,
		CodeLocations: s.CodeLocations,
	}
	// Labels arrive from a set, so their order is whatever the map
	// gave up. Sorting makes a listing stable between runs.
	sort.Strings(test.Labels)

	// A test's timeout is a duration string, unlike a suite's, which
	// is a number of nanoseconds.
	if s.Resources.Timeout != "" {
		timeout, err := time.ParseDuration(s.Resources.Timeout)
		if err != nil {
			return model.Test{}, fmt.Errorf("test %q of %s asks for an unreadable timeout %q: %w",
				s.Name, extension.Component, s.Resources.Timeout, err)
		}
		test.Timeout = timeout
	}
	return test, nil
}

// decode reads the JSON document an extension wrote, between whatever
// it logged on the way there and whatever it logs afterwards. Finding
// where the document ends is the decoder's job, not ours: it stops at
// the closing brace and leaves the rest alone, so there is no need to
// know how much noise follows, or any.
func decode(stdout []byte, into any) error {
	start := documentStart(stdout)
	if start < 0 {
		return fmt.Errorf("no JSON in its answer")
	}
	return json.NewDecoder(bytes.NewReader(stdout[start:])).Decode(into)
}

// documentStart is where the JSON an extension wrote begins, or -1.
// It is found by the line the document opens on rather than by the
// first brace in the output, because what extensions log on their way
// there is full of braces: one of them announces the oc command it is
// about to run, jsonpath selector and all.
func documentStart(stdout []byte) int {
	for offset := 0; offset < len(stdout); {
		line := stdout[offset:]
		if end := bytes.IndexByte(line, '\n'); end >= 0 {
			line = line[:end]
		}
		if opening := bytes.TrimLeft(line, " \t"); len(opening) > 0 && (opening[0] == '{' || opening[0] == '[') {
			return offset + len(line) - len(opening)
		}
		offset += len(line) + 1
	}
	return -1
}
