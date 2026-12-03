package suites

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/model"
)

// catalog builds a catalogue whose suites all come from one place,
// which is most tests. Who that place is does not matter to them.
func catalog(t *testing.T, suites ...Suite) *Catalog {
	t.Helper()
	built, err := NewCatalog([]Declaration{{By: "someone", Suites: suites}})
	require.NoError(t, err)
	return built
}

func test(name string, tags map[string]string, labels ...string) model.Test {
	return model.Test{Name: name, Source: "openshift:payload:mco", Tags: tags, Labels: labels}
}

func names(tests []model.Test) []string {
	got := make([]string, 0, len(tests))
	for _, test := range tests {
		got = append(got, test.Name)
	}
	return got
}

func TestSelectByTag(t *testing.T) {
	selected, err := catalog(t, Suite{
		Name:       "openshift/kit",
		Qualifiers: []string{`"kit" in tags && tags["kit"] == "true"`},
	}).Select("openshift/kit", []model.Test{
		test("in", map[string]string{"kit": "true"}),
		test("out", map[string]string{"kit": "false"}),
		test("silent", nil),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"in"}, names(selected))
}

// Qualifiers are read as alternatives, the way the extension
// interface reads them.
func TestQualifiersAreAlternatives(t *testing.T) {
	selected, err := catalog(t, Suite{
		Name:       "mixed",
		Qualifiers: []string{`"kit" in tags && tags["kit"] == "true"`, `name.contains("[Kit]")`},
	}).Select("mixed", []model.Test{
		test("by tag", map[string]string{"kit": "true"}),
		test("by name [Kit]", nil),
		test("by neither", nil),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"by tag", "by name [Kit]"}, names(selected))
}

func TestSelectOnEveryVariable(t *testing.T) {
	subject := model.Test{
		Name:          "the name",
		OriginalName:  "the original",
		Source:        "openshift:payload:mco",
		Labels:        []string{"Platform:aws"},
		CodeLocations: []string{"test/extended/mco.go:12"},
		Tags:          map[string]string{"kit": "true"},
	}

	for _, qualifier := range []string{
		`name == "the name"`,
		`originalName == "the original"`,
		`source == "openshift:payload:mco"`,
		`"Platform:aws" in labels`,
		`codeLocations.exists(l, l.contains("mco.go"))`,
		`tags["kit"] == "true"`,
	} {
		t.Run(qualifier, func(t *testing.T) {
			selected, err := catalog(t, Suite{Name: "s", Qualifiers: []string{qualifier}}).
				Select("s", []model.Test{subject})
			require.NoError(t, err)
			assert.Len(t, selected, 1)
		})
	}
}

// A test that declares no labels or tags has to be answerable, not an
// error: most tests declare neither.
func TestSelectOnATestThatDeclaresNothing(t *testing.T) {
	selected, err := catalog(t, Suite{
		Name:       "s",
		Qualifiers: []string{`"kit" in tags && tags["kit"] == "true"`, `"x" in labels`},
	}).Select("s", []model.Test{{Name: "bare"}})
	require.NoError(t, err)
	assert.Empty(t, selected)
}

// A child folds its qualifiers into the parent, so asking for the
// parent asks for everything underneath it.
func TestParentsAggregate(t *testing.T) {
	catalog, err := NewCatalog([]Declaration{
		{By: "the configuration", Suites: []Suite{{Name: "openshift/kit"}}},
		{By: "extension mco", Suites: []Suite{{
			Name:       "openshift/mco/kit",
			Parents:    []string{"openshift/kit"},
			Qualifiers: []string{`source == "mco"`},
		}}},
		{By: "extension etcd", Suites: []Suite{{
			Name:       "openshift/etcd/kit",
			Parents:    []string{"openshift/kit"},
			Qualifiers: []string{`source == "etcd"`},
		}}},
	})
	require.NoError(t, err)

	tests := []model.Test{
		{Name: "a", Source: "mco"},
		{Name: "b", Source: "etcd"},
		{Name: "c", Source: "other"},
	}

	aggregate, err := catalog.Select("openshift/kit", tests)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, names(aggregate))

	only, err := catalog.Select("openshift/mco/kit", tests)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, names(only), "a child keeps selecting only its own")
}

// Chains of any depth settle, which is why merging repeats until
// nothing moves.
func TestParentsAggregateThroughAChain(t *testing.T) {
	selected, err := catalog(t,
		Suite{Name: "grandchild", Parents: []string{"child"}, Qualifiers: []string{`name == "deep"`}},
		Suite{Name: "child", Parents: []string{"root"}},
		Suite{Name: "root"},
	).Select("root", []model.Test{{Name: "deep"}, {Name: "other"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"deep"}, names(selected))
}

// A component attaches its suite to an aggregate from its own code,
// without anybody having to declare that aggregate first.
func TestParentsAreCreatedWhenOnlyReferenced(t *testing.T) {
	selected, err := catalog(t, Suite{
		Name:       "openshift/mco/kit",
		Parents:    []string{"openshift/kit"},
		Qualifiers: []string{`source == "mco"`},
	}).Select("openshift/kit", []model.Test{{Name: "a", Source: "mco"}, {Name: "b"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, names(selected))
}

// The interface reads an empty qualifier set as "everything", which is
// safe when a suite is asked of the one binary that declared it. Here
// a suite reaches every provider, so an aggregate nobody contributed
// to has to refuse rather than quietly select the whole run.
func TestSuiteWithoutQualifiersSelectsNothing(t *testing.T) {
	_, err := catalog(t, Suite{Name: "empty"}).Select("empty", []model.Test{{Name: "a"}})
	assert.ErrorContains(t, err, "selects nothing")
}

func TestCatalogRejectsRepeatedNames(t *testing.T) {
	_, err := NewCatalog([]Declaration{
		{By: "extension mco", Suites: []Suite{{Name: "openshift/kit"}}},
		{By: "extension etcd", Suites: []Suite{{Name: "openshift/kit"}}},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "extension mco")
	assert.ErrorContains(t, err, "extension etcd")
}

func TestCatalogRejectsNamelessSuites(t *testing.T) {
	_, err := NewCatalog([]Declaration{{By: "extension mco", Suites: []Suite{{}}}})
	assert.ErrorContains(t, err, "extension mco declares a suite with no name")
}

func TestCatalogRejectsADeclarationThatNamesNoOne(t *testing.T) {
	_, err := NewCatalog([]Declaration{{Suites: []Suite{{Name: "s"}}}})
	assert.ErrorContains(t, err, "names no declarer")
}

func TestUnknownSuite(t *testing.T) {
	_, err := catalog(t, Suite{Name: "known", Qualifiers: []string{"true"}}).
		Select("unknown", nil)
	assert.ErrorContains(t, err, `no suite named "unknown"`)
}

func TestBrokenQualifiers(t *testing.T) {
	cases := map[string]struct {
		qualifier string
		want      string
	}{
		"not an expression": {`name ==`, "qualifier"},
		"unknown variable":  {`platform == "aws"`, "undeclared reference"},
		"not a boolean":     {`name`, "has to answer true or false"},
	}
	for title, tc := range cases {
		t.Run(title, func(t *testing.T) {
			_, err := catalog(t, Suite{Name: "s", Qualifiers: []string{tc.qualifier}}).
				Select("s", []model.Test{{Name: "a"}})
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// Reading a tag a test does not carry is an error in CEL, not a
// false. Most tests carry no tags, so the expression everybody writes
// first fails on nearly every test it meets. The interface behaves the
// same way, so kit-ci keeps the behaviour and explains it instead.
func TestUnguardedTagLookupFailsAndSaysWhy(t *testing.T) {
	_, err := catalog(t, Suite{
		Name:       "s",
		Qualifiers: []string{`tags["kit"] == "true"`},
	}).Select("s", []model.Test{{Name: "carries no tags"}})
	require.Error(t, err)
	assert.ErrorContains(t, err, "no such key")
	assert.ErrorContains(t, err, "'name' in tags && tags['name'] == 'value'")
}

func TestSuitesAreListedInOrder(t *testing.T) {
	listed := catalog(t,
		Suite{Name: "b", Parallelism: 4, TestTimeout: time.Hour},
		Suite{Name: "a"},
	).Suites()

	require.Len(t, listed, 2)
	assert.Equal(t, "a", listed[0].Name)
	assert.Equal(t, "b", listed[1].Name)
	assert.Equal(t, 4, listed[1].Parallelism)
	assert.Equal(t, time.Hour, listed[1].TestTimeout)
}
