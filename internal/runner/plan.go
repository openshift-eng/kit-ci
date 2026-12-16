package runner

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/naming"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

// A test declares its group with the kit.group tag or a
// kit.group:<name> label; either twice, or both disagreeing, is two
// groups, and a test runs in one. kit.group.serial says the group's
// tests run one at a time.
const (
	groupTag     = "kit.group"
	groupLabel   = "kit.group:"
	groupSerial  = "kit.group.serial"
	defaultGroup = "default"
)

// A Partition is one execution: a group of a suite's tests, with
// everything their execution asks for.
type Partition struct {
	// Suite and Group name the partition: the suite the tests were
	// selected through, and the group they declared.
	Suite string
	Group string
	// Tests are the partition's share, in selection order.
	Tests []model.Test
	// Execution is what the partition asks of whoever runs it.
	Execution Execution
}

// Plan settles the run: which tests, in which groups, with what
// concurrency, budget and artifacts, in what order. A run that cannot
// settle does not get half way through settling.
func Plan(catalog *suites.Catalog, tests []model.Test, opts Options) ([]Partition, error) {
	normalize(&opts)

	partitions := make([]Partition, 0, len(opts.Suites))
	for _, suiteName := range opts.Suites {
		suite, err := catalog.Suite(suiteName)
		if err != nil {
			return nil, err
		}
		selected, err := catalog.Select(suiteName, tests)
		if err != nil {
			return nil, err
		}
		if len(selected) == 0 {
			return nil, fmt.Errorf("the suite %q selects no tests: check its qualifiers against what the sources advertise", suiteName)
		}
		groups, err := splitGroups(suiteName, selected)
		if err != nil {
			return nil, err
		}

		for _, groupName := range sortedKeys(groups) {
			g := groups[groupName]
			parallel := suite.Parallelism
			if parallel == 0 {
				// The run's cap when it says one, and the group's own
				// size when it says nothing: parallel is the default.
				parallel = opts.ParallelTests
				if parallel <= 0 {
					parallel = len(g.tests)
				}
			}
			if g.serial {
				// A constraint wins over a budget.
				parallel = 1
			}
			runID, err := runIDFor(opts.RunID, groupName)
			if err != nil {
				return nil, fmt.Errorf("the suite %q, the group %q: %w", suiteName, groupName, err)
			}
			partitions = append(partitions, Partition{
				Suite: suiteName,
				Group: groupName,
				Tests: g.tests,
				Execution: Execution{
					Parallelism: parallel,
					Timeout:     suite.TestTimeout,
					RunID:       runID,
					ArtifactDir: filepath.Join(opts.ArtifactDir, naming.Sanitize(suiteName), naming.Sanitize(groupName), runID),
				},
			})
		}
	}

	// A test runs once per run: a second suite selecting it would have
	// analytics read a pass and a fail as a flake.
	claimed := make(map[string]string)
	for _, p := range partitions {
		for _, test := range p.Tests {
			if other, taken := claimed[test.Name]; taken {
				return nil, fmt.Errorf("the suite %q and the suite %q both select the test %q: a test runs once per run",
					other, p.Suite, test.Name)
			}
			claimed[test.Name] = p.Suite
		}
	}
	return partitions, nil
}

// group is a suite's tests that run together: one execution, one
// setup, normally one cluster. serial says they run one at a time.
type group struct {
	tests  []model.Test
	serial bool
}

// splitGroups splits a suite's tests into the groups they declare. A
// group reaching across sources is an error: a group is one
// execution, and an execution is one provider. Tests declaring no
// group run in the default group.
func splitGroups(suite string, tests []model.Test) (map[string]group, error) {
	groups := make(map[string]group)
	sources := make(map[string]map[string]bool)
	for _, test := range tests {
		name, err := groupOf(test)
		if err != nil {
			return nil, fmt.Errorf("the suite %q: %w", suite, err)
		}
		serial := serialOf(test)

		g := groups[name]
		g.tests = append(g.tests, test)
		// One serial member serializes everyone.
		g.serial = g.serial || serial
		groups[name] = g

		if sources[name] == nil {
			sources[name] = make(map[string]bool)
		}
		sources[name][test.Source] = true
	}

	for _, name := range sortedKeys(groups) {
		if name == defaultGroup || len(sources[name]) < 2 {
			continue
		}
		listed := make([]string, 0, len(sources[name]))
		for source := range sources[name] {
			listed = append(listed, fmt.Sprintf("%q", source))
		}
		sort.Strings(listed)
		return nil, fmt.Errorf("the suite %q: the group %q mixes the tests of %s: a group shares one execution, and an execution is one provider",
			suite, name, strings.Join(listed, ", "))
	}
	return groups, nil
}

// groupOf is the group a test runs in: the one it declares, or the
// default.
func groupOf(test model.Test) (string, error) {
	declared := make(map[string]bool)
	if name := test.Tags[groupTag]; name != "" {
		declared[name] = true
	}
	for _, label := range test.Labels {
		if name, ok := strings.CutPrefix(label, groupLabel); ok && name != "" {
			declared[name] = true
		}
	}

	switch len(declared) {
	case 0:
		return defaultGroup, nil
	case 1:
		for name := range declared {
			return name, nil
		}
	}

	listed := make([]string, 0, len(declared))
	for name := range declared {
		listed = append(listed, fmt.Sprintf("%q", name))
	}
	sort.Strings(listed)
	return "", fmt.Errorf("the test %q declares the groups %s: a test runs in one group",
		test.Name, strings.Join(listed, " and "))
}

// serialOf says whether a test declares its group serial: the label
// by presence, the tag with anything but "false".
func serialOf(test model.Test) bool {
	if value, ok := test.Tags[groupSerial]; ok && value != "false" {
		return true
	}
	for _, label := range test.Labels {
		if label == groupSerial {
			return true
		}
	}
	return false
}

// runIDFor is the execution id of one group. Unpinned it is fresh:
// the id names unguessable state and the clusters the sweep retires,
// so no two executions share one. Pinned it is the run's id carved
// per group — a rerun rejoins the same environments — but still
// unique per group, or concurrent groups would sweep each other.
func runIDFor(pinned, group string) (string, error) {
	if pinned == "" {
		return newRunID()
	}
	id := naming.Sanitize(pinned + "-" + group)
	if id == "" {
		return "", fmt.Errorf("the pinned run id %q says nothing", pinned)
	}
	return id, nil
}

// newRunID mints one: a UUID, without opinion on whose.
func newRunID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("minting a run id: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
