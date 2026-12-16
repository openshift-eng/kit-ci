// Package runner runs the suites a run names, one execution per group
// their tests declare, and reports what came back: a test that never
// answered is a failure, not an absence.
package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

// Executor runs a batch of tests, never a single one: providers with
// shared setup lose it when invoked per test. Each result carries the
// source of its test.
type Executor interface {
	Execute(ctx context.Context, tests []model.Test, execution Execution) ([]model.Result, error)
}

// Execution is what a group asks of whoever runs its tests.
type Execution struct {
	// Parallelism is how many of the group's tests may run at once.
	Parallelism int
	// Timeout bounds the execution. Zero means no bound.
	Timeout time.Duration
	// ArtifactDir is where the group's artifacts belong, unique to
	// the execution: nothing outside the group ever rejoins it.
	ArtifactDir string
	// RunID identifies the execution: what its KIT_CI_CLUSTER_LABELS
	// claims and the sweep retires when the group returns. It is
	// never empty from a plan.
	RunID string
}

// A SweepFunc retires what a group execution built, through its run
// id, once the group returns — whatever it returned. It answers with
// the names it matched, kept standing or not.
type SweepFunc func(ctx context.Context, runID string) ([]string, error)

// Options configure one run.
type Options struct {
	Suites []string
	// ParallelGroups bounds how many groups run at once.
	ParallelGroups int
	// ParallelTests is the concurrency of a group the suite declares
	// none for.
	ParallelTests int
	// ArtifactDir is the root of every group's artifacts.
	ArtifactDir string
	// RunID, when set, fixes every group's run id — the same id
	// carved per group — so a rerun of the same suites rejoins the
	// environments the run built. Empty is a fresh id per group.
	RunID string
	// Sweeper, when set, is called once per group, after it returns.
	Sweeper SweepFunc
	// OnSweep, when set, reports what a sweep did: names first, and
	// what went wrong.
	OnSweep func(runID string, names []string, err error)
	// OnResult, when set, is called once per result as groups finish.
	OnResult func(model.Result)
}

// Summary is the outcome of a run.
type Summary struct {
	Suites   int
	Groups   int
	Tests    int
	Passed   int
	Failed   int
	Skipped  int
	Blocking bool
}

// Run executes the planned partitions. An error means the run could
// not be planned or was interrupted; test failures are results. Each
// result carries the group it ran in.
func Run(ctx context.Context, catalog *suites.Catalog, tests []model.Test, executor Executor, opts Options) (Summary, []model.Result, error) {
	normalize(&opts)

	partitions, err := Plan(catalog, tests, opts)
	if err != nil {
		return Summary{}, nil, err
	}

	var (
		mu      sync.Mutex
		results []model.Result
	)
	// Workers pull partitions in order; how many pull at once is the
	// run's bound on live clusters — zero is every group.
	workers := opts.ParallelGroups
	if workers <= 0 || workers > len(partitions) {
		workers = len(partitions)
	}
	jobs := make(chan Partition)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case p, ok := <-jobs:
					if !ok {
						return
					}
					found, err := executor.Execute(ctx, p.Tests, p.Execution)
					for i := range found {
						found[i].Group = p.Group
					}
					settled := reconcile(p, found, err)

					mu.Lock()
					results = append(results, settled...)
					mu.Unlock()
					if opts.OnResult != nil {
						for _, result := range settled {
							opts.OnResult(result)
						}
					}
					sweep(ctx, opts, p.Execution.RunID)
				}
			}
		}()
	}
	for _, p := range partitions {
		select {
		case jobs <- p:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return summarize(opts, partitions, results), results, fmt.Errorf("run interrupted: %w", ctx.Err())
		}
	}
	close(jobs)
	wg.Wait()

	summary := summarize(opts, partitions, results)
	if ctx.Err() != nil {
		return summary, results, fmt.Errorf("run interrupted: %w", ctx.Err())
	}
	return summary, results, nil
}

// sweep retires what a group execution built, whatever its outcome:
// a failed group is swept as readily as a clean one, and so is an
// interrupted run — the interrupt must not leak its clusters. A
// cancellation that stopped the group does not stop the sweep.
func sweep(ctx context.Context, opts Options, runID string) {
	if opts.Sweeper == nil || runID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()

	names, err := opts.Sweeper(ctx, runID)
	if opts.OnSweep != nil {
		opts.OnSweep(runID, names, err)
	}
}

// reconcile matches what was asked against what came back: a test
// with no result fails with the execution's reason, and a result
// nobody asked for is kept anyway.
func reconcile(p Partition, found []model.Result, err error) []model.Result {
	results := found
	reason := ""
	if err != nil {
		reason = err.Error()
	}

	answered := make(map[string]bool, len(found))
	for _, result := range found {
		answered[result.Name] = true
	}
	for _, test := range p.Tests {
		if answered[test.Name] {
			continue
		}
		why := "produced no result"
		if reason != "" {
			why = reason
		}
		results = append(results, model.Result{
			Name:   test.Name,
			Status: model.StatusFailed,
			Fatal:  true,
			Error:  why,
			Group:  p.Group,
			Source: test.Source,
		})
	}
	return results
}

func summarize(opts Options, partitions []Partition, results []model.Result) Summary {
	var summary Summary
	summary.Suites = len(opts.Suites)
	summary.Groups = len(partitions)
	for _, result := range results {
		summary.Tests++
		switch result.Status {
		case model.StatusPassed:
			summary.Passed++
		case model.StatusSkipped:
			summary.Skipped++
		default:
			summary.Failed++
		}
		if result.IsFatal() {
			summary.Blocking = true
		}
	}
	return summary
}

func normalize(opts *Options) {
	// Parallel defaults are parallel: every group, every test of a
	// group. The flags are caps, and kit.group.serial is the
	// constraint that wins over both.
	if opts.ParallelGroups < 0 {
		opts.ParallelGroups = 0
	}
	if opts.ParallelTests < 0 {
		opts.ParallelTests = 0
	}
	if opts.ArtifactDir == "" {
		opts.ArtifactDir = "artifacts"
	}
	if abs, err := filepath.Abs(opts.ArtifactDir); err == nil {
		opts.ArtifactDir = abs
	}
	// A suite named twice runs once.
	if len(opts.Suites) > 1 {
		seen := make(map[string]bool, len(opts.Suites))
		suites := make([]string, 0, len(opts.Suites))
		for _, name := range opts.Suites {
			if seen[name] {
				continue
			}
			seen[name] = true
			suites = append(suites, name)
		}
		opts.Suites = suites
	}
}
