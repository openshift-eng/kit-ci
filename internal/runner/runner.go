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
// shared setup lose it when invoked per test.
type Executor interface {
	Execute(ctx context.Context, tests []model.Test, execution Execution) ([]model.Result, error)
}

// Execution is what a group asks of whoever runs its tests.
type Execution struct {
	// Parallelism is how many of the group's tests may run at once.
	Parallelism int
	// Timeout bounds the execution. Zero means no bound.
	Timeout time.Duration
	// ArtifactDir is where the group's artifacts belong.
	ArtifactDir string
}

// Options configure one run.
type Options struct {
	Suites []string
	// ParallelGroups bounds how many groups run at once.
	ParallelGroups int
	// ParallelTests is the concurrency of a group the suite declares
	// none for.
	ParallelTests int
	ArtifactDir   string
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
// not be planned or was interrupted; test failures are results.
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
	// Workers pull partitions in order, so a serial run is a
	// reproducible one.
	jobs := make(chan Partition)
	var wg sync.WaitGroup
	for i := 0; i < opts.ParallelGroups; i++ {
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
					settled := reconcile(p.Tests, found, err)

					mu.Lock()
					results = append(results, settled...)
					mu.Unlock()
					if opts.OnResult != nil {
						for _, result := range settled {
							opts.OnResult(result)
						}
					}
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

// reconcile matches what was asked against what came back: a test
// with no result fails with the execution's reason, and a result
// nobody asked for is kept anyway.
func reconcile(tests []model.Test, found []model.Result, err error) []model.Result {
	results := found
	reason := ""
	if err != nil {
		reason = err.Error()
	}

	answered := make(map[string]bool, len(found))
	for _, result := range found {
		answered[result.Name] = true
	}
	for _, test := range tests {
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
	if opts.ParallelGroups < 1 {
		opts.ParallelGroups = 1
	}
	if opts.ParallelTests < 1 {
		opts.ParallelTests = 1
	}
	if opts.ArtifactDir == "" {
		opts.ArtifactDir = "artifacts"
	}
	if abs, err := filepath.Abs(opts.ArtifactDir); err == nil {
		opts.ArtifactDir = abs
	}
}
