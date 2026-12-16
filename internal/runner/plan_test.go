package runner

import (
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

// oneSuite builds a catalogue with the one suite most tests need.
func oneSuite(t *testing.T, suite suites.Suite) *suites.Catalog {
	t.Helper()
	built, err := suites.NewCatalog([]suites.Declaration{{By: "the tests", Suites: []suites.Suite{suite}}})
	require.NoError(t, err)
	return built
}

// The tests of a suite are split into the groups they declare, each
// group one partition with its own artifact directory — which is what
// gives each group its own cluster — in name order, the default
// first.
func TestPlanPartitionsTheGroups(t *testing.T) {
	all := []model.Test{
		{Name: "a1", Source: "mco", Tags: map[string]string{"kit.group": "one"}},
		{Name: "a2", Source: "mco", Tags: map[string]string{"kit.group": "one"}},
		{Name: "b1", Source: "mco", Tags: map[string]string{"kit.group": "two"}},
		{Name: "d1", Source: "mco"},
	}

	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), all, Options{Suites: []string{"suite/mco"}, ArtifactDir: "/artifacts", RunID: "pinned"})
	require.NoError(t, err)

	assert.Equal(t, []Partition{
		{Suite: "suite/mco", Group: "default", Tests: []model.Test{all[3]},
			Execution: Execution{Parallelism: 1, RunID: "pinned-default", ArtifactDir: "/artifacts/suite-mco/default/pinned-default"}},
		{Suite: "suite/mco", Group: "one", Tests: []model.Test{all[0], all[1]},
			Execution: Execution{Parallelism: 2, RunID: "pinned-one", ArtifactDir: "/artifacts/suite-mco/one/pinned-one"}},
		{Suite: "suite/mco", Group: "two", Tests: []model.Test{all[2]},
			Execution: Execution{Parallelism: 1, RunID: "pinned-two", ArtifactDir: "/artifacts/suite-mco/two/pinned-two"}},
	}, partitions)
}

// A ginkgo-built spec carries labels without any glue code, so the
// group is read from a kit.group:<name> label as readily as from the
// tag: the natural act of writing a ginkgo label is the whole
// declaration.
func TestPlanReadsTheGroupFromALabel(t *testing.T) {
	all := []model.Test{
		{Name: "a1", Source: "mco", Labels: []string{"kit.group:one"}},
		{Name: "a2", Source: "mco", Labels: []string{"kit.group:one"}},
		{Name: "b1", Source: "mco", Labels: []string{"kit.group:two"}},
		{Name: "d1", Source: "mco"},
	}

	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), all, Options{Suites: []string{"suite/mco"}, ArtifactDir: "/artifacts"})
	require.NoError(t, err)

	require.Len(t, partitions, 3)
	assert.Equal(t, "one", partitions[1].Group)
	assert.Equal(t, []model.Test{all[0], all[1]}, partitions[1].Tests)
}

// The suite's words become the partition's: its concurrency, its
// budget, and the artifact directory underneath the suite's.
func TestPlanPassesTheSuitesWords(t *testing.T) {
	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
		Parallelism: 7, TestTimeout: time.Hour,
	}), []model.Test{{Name: "t1", Source: "mco"}},
		Options{Suites: []string{"suite/mco"}, ParallelTests: 3, ArtifactDir: "/artifacts", RunID: "pinned"})
	require.NoError(t, err)

	require.Len(t, partitions, 1)
	assert.Equal(t, Execution{
		Parallelism: 7,
		Timeout:     time.Hour,
		RunID:       "pinned-default",
		ArtifactDir: "/artifacts/suite-mco/default/pinned-default",
	}, partitions[0].Execution, "the suite's own parallelism wins over the run's")
}

// A suite that declares no concurrency of its own takes the run's.
func TestPlanDefaultsTheParallelism(t *testing.T) {
	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), []model.Test{{Name: "t1", Source: "mco"}},
		Options{Suites: []string{"suite/mco"}, ParallelTests: 5})
	require.NoError(t, err)

	require.Len(t, partitions, 1)
	assert.Equal(t, 5, partitions[0].Execution.Parallelism)
}

// One test in a group asking to run one at a time serializes the
// whole group — the safe direction is the only direction — and it
// wins over the suite's parallelism, because a constraint is not a
// budget.
func TestPlanSerializesAGroupWhenOneTestAsks(t *testing.T) {
	all := []model.Test{
		{Name: "s1", Source: "mco", Tags: map[string]string{"kit.group": "careful"}},
		{Name: "s2", Source: "mco", Tags: map[string]string{"kit.group": "careful", "kit.group.serial": "true"}},
		{Name: "s3", Source: "mco", Tags: map[string]string{"kit.group": "careful"}},
		{Name: "f1", Source: "mco", Tags: map[string]string{"kit.group": "fast"}},
	}

	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`}, Parallelism: 4,
	}), all, Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	require.Len(t, partitions, 2)
	assert.Equal(t, "careful", partitions[0].Group)
	assert.Equal(t, 1, partitions[0].Execution.Parallelism)
	assert.Equal(t, "fast", partitions[1].Group)
	assert.Equal(t, 4, partitions[1].Execution.Parallelism)
}

// The label says serial by presence, the way a ginkgo-built spec
// carries it — and it reaches the default group as readily as a named
// one.
func TestPlanReadsSerialFromALabel(t *testing.T) {
	plain := []model.Test{
		{Name: "d1", Source: "mco"},
		{Name: "d2", Source: "mco", Labels: []string{"kit.group.serial"}},
	}

	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`}, Parallelism: 4,
	}), plain, Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	require.Len(t, partitions, 1)
	assert.Equal(t, 1, partitions[0].Execution.Parallelism)
}

// kit.group:serial is a group named "serial", not the flag: the colon
// and the dot do different things, and mixing them up must not
// serialize anything quietly.
func TestPlanTreatsColonSerialAsAName(t *testing.T) {
	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`}, Parallelism: 4,
	}), []model.Test{{Name: "n1", Source: "mco", Labels: []string{"kit.group:serial"}}},
		Options{Suites: []string{"suite/mco"}, ArtifactDir: "/artifacts", RunID: "pinned"})
	require.NoError(t, err)

	require.Len(t, partitions, 1)
	assert.Equal(t, "serial", partitions[0].Group)
	assert.Equal(t, 4, partitions[0].Execution.Parallelism, "no flag was declared, only a name")
	assert.Equal(t, "/artifacts/suite-mco/serial/pinned-serial", partitions[0].Execution.ArtifactDir)
}

// Unpinned, every group of every run gets a fresh id: the id names
// unguessable state and unguessable clusters, so no execution ever
// rejoins another's.
func TestPlanGivesFreshRunIDs(t *testing.T) {
	all := []model.Test{
		{Name: "a", Source: "mco", Tags: map[string]string{"kit.group": "one"}},
		{Name: "b", Source: "mco", Tags: map[string]string{"kit.group": "two"}},
	}
	first, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), all, Options{Suites: []string{"suite/mco"}, ArtifactDir: "/artifacts"})
	require.NoError(t, err)
	second, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), all, Options{Suites: []string{"suite/mco"}, ArtifactDir: "/artifacts"})
	require.NoError(t, err)

	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	ids := make(map[string]bool)
	for _, partitions := range [][]Partition{first, second} {
		for _, p := range partitions {
			assert.Regexp(t, uuid, p.Execution.RunID, "a fresh run id is a UUID")
			assert.False(t, ids[p.Execution.RunID], "a run reuses the id %q", p.Execution.RunID)
			ids[p.Execution.RunID] = true

			// The id is a folder of the artifacts, under the
			// group's: unguessable, so nothing outside rejoins it.
			assert.Equal(t, filepath.Join("/artifacts", "suite-mco", p.Group, p.Execution.RunID),
				p.Execution.ArtifactDir)
		}
	}
	assert.Len(t, ids, 4, "two groups, two plans, four different ids")
}

// Declaring two groups — twice by label, or by tag and label — is
// refused: a test runs in one group.
func TestPlanRefusesATestInTwoGroups(t *testing.T) {
	cases := map[string]model.Test{
		"two labels": {
			Name: "greedy", Source: "mco",
			Labels: []string{"kit.group:one", "kit.group:two"},
		},
		"tag and label": {
			Name: "both ways", Source: "mco",
			Tags:   map[string]string{"kit.group": "one"},
			Labels: []string{"kit.group:two"},
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Plan(oneSuite(t, suites.Suite{
				Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
			}), []model.Test{test}, Options{Suites: []string{"suite/mco"}})
			require.Error(t, err)
			assert.ErrorContains(t, err, "declares the groups")
			assert.ErrorContains(t, err, `"one" and "two"`)
		})
	}
}

// The two dialects saying the same thing is one declaration, not a
// conflict.
func TestPlanAcceptsTheSameGroupBothWays(t *testing.T) {
	test := model.Test{
		Name: "agreeing", Source: "mco",
		Tags:   map[string]string{"kit.group": "one"},
		Labels: []string{"kit.group:one"},
	}

	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), []model.Test{test}, Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	require.Len(t, partitions, 1)
	assert.Equal(t, "one", partitions[0].Group)
}

// A declared group reaching across two providers cannot be honored:
// the tests would not share an execution, so it is refused rather
// than silently split into two clusters.
func TestPlanRefusesAGroupSpanningProviders(t *testing.T) {
	grouped := []model.Test{
		{Name: "mco-drain", Source: "mco", Tags: map[string]string{"kit.group": "drain"}},
		{Name: "etcd-drain", Source: "etcd", Tags: map[string]string{"kit.group": "drain"}},
	}

	_, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/both", Qualifiers: []string{`source == "mco" || source == "etcd"`},
	}), grouped, Options{Suites: []string{"suite/both"}})
	require.Error(t, err)
	assert.ErrorContains(t, err, `the group "drain"`)
	assert.ErrorContains(t, err, `"etcd"`)
	assert.ErrorContains(t, err, `"mco"`)
	assert.ErrorContains(t, err, "one provider")
}

// The default group is not a declaration: tests of several providers
// that declare nothing are one partition, and the provider splits
// them without complaint.
func TestPlanPassesTheDefaultGroupAcrossProviders(t *testing.T) {
	plain := []model.Test{
		{Name: "mco-plain", Source: "mco"},
		{Name: "etcd-plain", Source: "etcd"},
	}

	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/both", Qualifiers: []string{`source == "mco" || source == "etcd"`},
	}), plain, Options{Suites: []string{"suite/both"}})
	require.NoError(t, err)

	require.Len(t, partitions, 1)
	assert.Equal(t, "default", partitions[0].Group)
	assert.Equal(t, plain, partitions[0].Tests)
}

func TestPlanRefusesWhatCannotRun(t *testing.T) {
	built, err := suites.NewCatalog([]suites.Declaration{
		{By: "the tests", Suites: []suites.Suite{
			{Name: "suite/mco", Qualifiers: []string{`source == "mco"`}},
			{Name: "suite/empty", Qualifiers: []string{`source == "nobody"`}},
		}},
	})
	require.NoError(t, err)

	cases := map[string]struct {
		suite string
		want  string
	}{
		"unknown":         {"suite/nobody", `no suite named "suite/nobody"`},
		"selects nothing": {"suite/empty", "selects no tests"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Plan(built, tests("mco"), Options{Suites: []string{tc.suite}})
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// Only a tag reading "false" says no: a label, or a tag with any
// other value, reads as serial — the safe direction for a muddle.
func TestPlanReadsSerialLeniently(t *testing.T) {
	cases := map[string]struct {
		test model.Test
		want int
	}{
		"tag true":          {model.Test{Tags: map[string]string{"kit.group.serial": "true"}}, 1},
		"tag empty":         {model.Test{Tags: map[string]string{"kit.group.serial": ""}}, 1},
		"tag garbage":       {model.Test{Tags: map[string]string{"kit.group.serial": "maybe"}}, 1},
		"label":             {model.Test{Labels: []string{"kit.group.serial"}}, 1},
		"false and a label": {model.Test{Tags: map[string]string{"kit.group.serial": "false"}, Labels: []string{"kit.group.serial"}}, 1},
		"tag false":         {model.Test{Tags: map[string]string{"kit.group.serial": "false"}}, 4},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			test := tc.test
			test.Name, test.Source = "t", "mco"

			partitions, err := Plan(oneSuite(t, suites.Suite{
				Name: "suite/mco", Qualifiers: []string{`source == "mco"`}, Parallelism: 4,
			}), []model.Test{test}, Options{Suites: []string{"suite/mco"}})
			require.NoError(t, err)
			require.Len(t, partitions, 1)
			assert.Equal(t, tc.want, partitions[0].Execution.Parallelism)
		})
	}
}

// A test runs once per run: a parent suite selects everything its
// children do — the aggregation is the point of parents — so parent
// and child together would run their shared tests twice. Refused,
// like everything else a run cannot do: run them as two runs.
func TestPlanRefusesASuiteAndItsParent(t *testing.T) {
	built, err := suites.NewCatalog([]suites.Declaration{{By: "the tests", Suites: []suites.Suite{
		{Name: "openshift/mco/integration"},
		{Name: "openshift/mco/smoke", Qualifiers: []string{`"smoke" in labels`}, Parents: []string{"openshift/mco/integration"}},
	}}})
	require.NoError(t, err, "the parent adopts its child's qualifiers, which is the aggregation")

	_, err = Plan(built, []model.Test{{Name: "a-smoke-test", Source: "mco", Labels: []string{"smoke"}}},
		Options{Suites: []string{"openshift/mco/integration", "openshift/mco/smoke"}, ArtifactDir: "/artifacts"})
	assert.ErrorContains(t, err,
		`the suite "openshift/mco/integration" and the suite "openshift/mco/smoke" both select the test "a-smoke-test"`)
}

// A suite named twice is named once: the run does not do it twice.
func TestPlanNamesASuiteOnce(t *testing.T) {
	partitions, err := Plan(oneSuite(t, suites.Suite{
		Name: "suite/mco", Qualifiers: []string{`source == "mco"`},
	}), []model.Test{{Name: "t1", Source: "mco"}},
		Options{Suites: []string{"suite/mco", "suite/mco"}, ArtifactDir: "/artifacts"})
	require.NoError(t, err, "the suite is named once, not run twice")
	assert.Len(t, partitions, 1)
}
