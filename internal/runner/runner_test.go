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

// Each result is stamped with where it ran: the group is the run's to
// say, the source the executor's.
func TestRunStampsResultsWithWhereTheyRan(t *testing.T) {
	executor := executor{execute: func(_ context.Context, tests []model.Test, _ Execution) ([]model.Result, error) {
		var results []model.Result
		for _, test := range tests {
			result := passed(test.Name)
			result.Source = test.Source
			results = append(results, result)
		}
		return results, nil
	}}

	summary, results, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Tests)
	require.Len(t, results, 1)
	assert.Equal(t, "mco", results[0].Source, "the source is the executor's stamp")
	assert.Equal(t, "default", results[0].Group, "the group is the run's stamp")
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
	assert.Equal(t, "mco", results[1].Source, "a synthesized result is still somebody's")
	assert.Equal(t, "default", results[1].Group, "the group is the run's stamp")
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

// Unbounded is the default: every group of the run runs at once —
// kit exists to hold N clusters, so the run says no timid default of
// its own. The flag is a cap, not a switch.
func TestRunRunsEveryGroupAtOnceByDefault(t *testing.T) {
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
		Options{Suites: []string{"suite/mco"}})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Suites)
	assert.Equal(t, 3, summary.Groups)
	assert.Equal(t, int32(3), peak.Load(), "no bound said, all three groups ran at once")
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

// A group returning is when the sweep runs: every group, once, with
// the id its executions carried — and it does not take the group's
// failures out on the report.
func TestRunSweepsWhenAGroupReturns(t *testing.T) {
	var seen string
	executor := executor{execute: func(_ context.Context, _ []model.Test, execution Execution) ([]model.Result, error) {
		seen = execution.RunID
		if seen == "" {
			return nil, errors.New("no run id in the execution")
		}
		return []model.Result{passed("test-of-mco")}, nil
	}}

	var swept []string
	var names []string
	summary, _, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{
			Suites: []string{"suite/mco"},
			Sweeper: func(_ context.Context, runID string) ([]string, error) {
				swept = append(swept, runID)
				return []string{"a-cluster"}, nil
			},
			OnSweep: func(runID string, got []string, sweepErr error) {
				require.NoError(t, sweepErr)
				names = got
			},
		})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Passed)
	assert.Equal(t, []string{seen}, swept, "the sweep sees the execution's own id")
	assert.Equal(t, []string{"a-cluster"}, names, "what the sweep matched is reported")
}

// A broken group is swept as any other: ephemerality is the
// contract, and a cluster left behind by a failure is still a cluster
// left behind.
func TestRunSweepsAFailedGroup(t *testing.T) {
	executor := executor{execute: func(_ context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		return nil, errors.New("the binary exploded")
	}}

	var swept int
	_, _, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{
			Suites:  []string{"suite/mco"},
			Sweeper: func(context.Context, string) ([]string, error) { swept++; return nil, nil },
		})
	require.NoError(t, err, "a broken execution is reported, not fatal to the run")
	assert.Equal(t, 1, swept)
}

// The interrupt that stopped the group does not stop its sweep — a
// cancelled context would cancel the destroys and leak the clusters.
func TestRunSweepsAfterAnInterrupt(t *testing.T) {
	executor := executor{execute: func(ctx context.Context, _ []model.Test, _ Execution) ([]model.Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	swept := make(chan string, 1)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	_, _, err := Run(ctx, catalog(t, "mco"), tests("mco"), executor,
		Options{
			Suites: []string{"suite/mco"},
			Sweeper: func(sweepCtx context.Context, runID string) ([]string, error) {
				select {
				case swept <- runID:
				default:
				}
				// The sweep runs after the cancellation: uncancellable,
				// or the destroys would die with the group.
				return nil, sweepCtx.Err()
			},
		})
	require.ErrorContains(t, err, "run interrupted")

	select {
	case id := <-swept:
		assert.NotEmpty(t, id)
	case <-time.After(2 * time.Second):
		t.Fatal("the interrupted group was never swept")
	}
}

// A sweep that fails says so without failing the run: its clusters
// are the ones leaked, not the whole report.
func TestRunReportsASweepFailureQuietly(t *testing.T) {
	executor := executor{execute: func(_ context.Context, tests []model.Test, _ Execution) ([]model.Result, error) {
		return []model.Result{passed(tests[0].Name)}, nil
	}}

	var heard error
	summary, _, err := Run(context.Background(), catalog(t, "mco"), tests("mco"), executor,
		Options{
			Suites:  []string{"suite/mco"},
			Sweeper: func(context.Context, string) ([]string, error) { return nil, errors.New("daemon gone") },
			OnSweep: func(_ string, _ []string, sweepErr error) { heard = sweepErr },
		})
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Passed, "the tests stand on their own")
	assert.EqualError(t, heard, "daemon gone")
}
