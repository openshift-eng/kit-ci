package runner

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

// executor answers the way a test wants it to.
type executor struct {
	execute func(ctx context.Context, tests []model.Test, execution Execution) ([]model.Result, error)
}

func (e executor) Execute(ctx context.Context, tests []model.Test, execution Execution) ([]model.Result, error) {
	return e.execute(ctx, tests, execution)
}

// catalog builds a catalogue with one suite per distinct source,
// which is most tests.
func catalog(t *testing.T, sources ...string) *suites.Catalog {
	t.Helper()
	declared := make([]suites.Declaration, 0, len(sources))
	for _, source := range sources {
		declared = append(declared, suites.Declaration{
			By: "the tests",
			Suites: []suites.Suite{{
				Name:       "suite/" + source,
				Qualifiers: []string{`source == "` + source + `"`},
			}},
		})
	}
	built, err := suites.NewCatalog(declared)
	require.NoError(t, err)
	return built
}

func tests(sources ...string) []model.Test {
	out := make([]model.Test, 0, len(sources))
	for _, source := range sources {
		out = append(out, model.Test{Name: "test-of-" + source, Source: source})
	}
	return out
}

func passed(name string) model.Result {
	return model.Result{Name: name, Status: model.StatusPassed, Fatal: true}
}

func failed(name string, fatal bool) model.Result {
	return model.Result{Name: name, Status: model.StatusFailed, Fatal: fatal, Error: "boom"}
}

func TestRunReportsWhatCameBack(t *testing.T) {
	executor := executor{execute: func(_ context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		return []model.Result{passed("test-of-mco"), failed("other-of-mco", true)}, nil
	}}

	var seen []model.Result
	summary, results, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{
			Suites:   []string{"suite/mco"},
			OnResult: func(r model.Result) { seen = append(seen, r) },
		})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Suites)
	assert.Equal(t, 1, summary.Groups)
	assert.Equal(t, 2, summary.Tests)
	assert.Equal(t, 1, summary.Passed)
	assert.Equal(t, 1, summary.Failed)
	assert.True(t, summary.Blocking)
	assert.Len(t, results, 2)
	assert.Len(t, seen, 2, "results are reported as their groups finish")
}

// A test with no result is a failure, not an absence: a process dying
// mid-group must not make its tests disappear from the report.
func TestRunSynthesizesMissingResults(t *testing.T) {
	executor := executor{execute: func(_ context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		// A result for a test nobody selected: the selected one
		// never answered.
		return []model.Result{passed("an-uninvited-result")}, nil
	}}

	summary, results, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Passed)
	assert.Equal(t, 1, summary.Failed)
	require.Len(t, results, 2)
	assert.Equal(t, "an-uninvited-result", results[0].Name, "a result nobody asked for is kept anyway")
	assert.Equal(t, "test-of-mco", results[1].Name)
	assert.Contains(t, results[1].Error, "produced no result")
	assert.True(t, results[1].IsFatal(), "a test that never answered is treated as blocking")
}

// The failure of an execution is the failure of its tests, with the
// reason.
func TestRunReportsAnExecutionFailure(t *testing.T) {
	executor := executor{execute: func(_ context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		return nil, errors.New("the binary exploded")
	}}

	summary, results, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err, "a broken execution is reported, not fatal to the run")

	assert.Equal(t, 1, summary.Failed)
	assert.Equal(t, 1, summary.Tests)
	assert.Equal(t, "test-of-mco", results[0].Name)
	assert.Contains(t, results[0].Error, "the binary exploded")
}

func TestRunInformingFailureDoesNotBlock(t *testing.T) {
	executor := executor{execute: func(_ context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		return []model.Result{failed("test-of-mco", false)}, nil
	}}

	summary, _, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Failed)
	assert.False(t, summary.Blocking, "an informing failure is reported but does not fail the run")
}

// How many groups run at once is what bounds how many clusters exist
// at once — the groups of one suite as much as the groups of several.
func TestRunBoundsConcurrentGroups(t *testing.T) {
	var running, peak atomic.Int32

	built, err := suites.NewCatalog([]suites.Declaration{
		{By: "the tests", Suites: []suites.Suite{{
			Name:       "suite/mco",
			Qualifiers: []string{`source == "mco"`},
		}}},
	})
	require.NoError(t, err)
	grouped := []model.Test{
		{Name: "a", Source: "mco", Tags: map[string]string{"kit.group": "one"}},
		{Name: "b", Source: "mco", Tags: map[string]string{"kit.group": "two"}},
		{Name: "c", Source: "mco", Tags: map[string]string{"kit.group": "three"}},
	}

	executor := executor{execute: func(ctx context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		current := running.Add(1)
		for {
			old := peak.Load()
			if current <= old || peak.CompareAndSwap(old, current) {
				break
			}
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-ctx.Done():
		}
		running.Add(-1)
		return nil, nil
	}}

	summary, _, err := Run(context.Background(), built, grouped, executor,
		Options{Suites: []string{"suite/mco"}, ParallelGroups: 2})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Suites)
	assert.Equal(t, 3, summary.Groups)
	assert.Equal(t, int32(2), peak.Load(), "three groups through a bound of two never run three at once")
}

// Everything is settled before anything runs: a run that cannot be
// planned does not get half way through running.
func TestRunSettlesBeforeRunning(t *testing.T) {
	var ran atomic.Int32
	executor := executor{execute: func(_ context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		ran.Add(1)
		return nil, nil
	}}

	built, err := suites.NewCatalog([]suites.Declaration{
		{By: "the tests", Suites: []suites.Suite{
			{Name: "suite/mco", Qualifiers: []string{`source == "mco"`}},
		}},
	})
	require.NoError(t, err)

	_, _, err = Run(context.Background(), built, tests("mco"), executor,
		Options{Suites: []string{"suite/mco", "suite/nobody"}})
	require.Error(t, err)
	assert.Zero(t, ran.Load(), "the good suite never ran")
}

// Interrupting the run stops it and says so.
func TestRunIsInterruptible(t *testing.T) {
	var mu sync.Mutex
	started := false
	executor := executor{execute: func(ctx context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		mu.Lock()
		started = true
		mu.Unlock()
		<-ctx.Done()
		return nil, ctx.Err()
	}}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	_, _, err := Run(ctx, catalog(t, "mco"), tests("mco"), executor, Options{Suites: []string{"suite/mco"}})
	require.ErrorContains(t, err, "run interrupted")
	mu.Lock()
	defer mu.Unlock()
	assert.True(t, started)
}
