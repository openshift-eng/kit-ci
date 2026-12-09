package ote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/runner"
)

// Executor runs tests through the extension interface: one run-test
// invocation per binary, one after another.
type Executor struct {
	run Runner
	// binaries maps a test's source to the binary that runs it.
	binaries map[string]string
}

// NewExecutor wires an executor over what discovery found.
func NewExecutor(run Runner, found *Discovered) *Executor {
	binaries := make(map[string]string, len(found.Extensions))
	for _, extension := range found.Extensions {
		binaries[extension.Component.String()] = extension.Binary
	}
	return &Executor{run: run, binaries: binaries}
}

// Execute implements runner.Executor.
func (e *Executor) Execute(ctx context.Context, tests []model.Test, execution runner.Execution) ([]model.Result, error) {
	bySource := make(map[string][]model.Test)
	for _, test := range tests {
		bySource[test.Source] = append(bySource[test.Source], test)
	}
	sources := make([]string, 0, len(bySource))
	for source := range bySource {
		sources = append(sources, source)
	}
	sort.Strings(sources)

	var results []model.Result
	for _, source := range sources {
		binary, known := e.binaries[source]
		if !known {
			return nil, fmt.Errorf("no test binary provides the tests of %q", source)
		}
		found, err := e.invoke(ctx, binary, source, bySource[source], execution)
		results = append(results, found...)
		if err != nil {
			return results, err
		}
	}
	return results, nil
}

// invoke runs one binary's share of a suite.
func (e *Executor) invoke(ctx context.Context, binary, source string, tests []model.Test, execution runner.Execution) ([]model.Result, error) {
	args := []string{"run-test", "-o", "jsonl"}
	for _, test := range tests {
		args = append(args, "-n", test.Name)
	}
	// The command's own default is ten; concurrency is always said.
	args = append(args, "-c", strconv.Itoa(execution.Parallelism))
	if execution.Timeout > 0 {
		args = append(args, "--timeout", execution.Timeout.String())
	}

	dir := filepath.Join(execution.ArtifactDir, sanitize(source))
	// The interface spells this directory two ways.
	env := append(os.Environ(),
		"ARTIFACT_DIR="+dir,
		"EXTENSION_ARTIFACT_DIR="+dir,
		"EXTENSION_ARTIFACTS_DIR="+dir,
	)

	stdout, err := e.run.Run(ctx, binary, args, env)
	results := parseResults(stdout)

	switch {
	case err == nil:
		return results, nil
	case ctx.Err() != nil:
		// An interrupted execution says so, results or no results.
		return results, fmt.Errorf("running the tests of %s: %w", source, ctx.Err())
	case len(results) > 0:
		// A non-zero exit reports failed tests, not a broken run.
		return results, nil
	default:
		return nil, fmt.Errorf("running the tests of %s: %w", source, err)
	}
}

// wireResult is one line of run-test output.
type wireResult struct {
	Name      string        `json:"name"`
	Lifecycle string        `json:"lifecycle"`
	Duration  time.Duration `json:"duration"`
	Result    string        `json:"result"`
	Output    string        `json:"output"`
	Error     string        `json:"error,omitempty"`
}

// parseResults reads the result lines an invocation wrote; anything
// else it wrote is skipped.
func parseResults(stdout []byte) []model.Result {
	var results []model.Result
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			continue
		}
		var wire wireResult
		if err := json.Unmarshal(line, &wire); err != nil {
			continue
		}
		if wire.Name == "" || wire.Result == "" {
			continue
		}

		status := model.StatusFailed
		switch wire.Result {
		case "passed":
			status = model.StatusPassed
		case "skipped":
			status = model.StatusSkipped
		}
		// The interface's "informing" is the only lifecycle whose
		// failures do not fail the run.
		results = append(results, model.Result{
			Name:     wire.Name,
			Fatal:    wire.Lifecycle != "informing",
			Status:   status,
			Duration: wire.Duration,
			Output:   wire.Output,
			Error:    wire.Error,
		})
	}
	return results
}

// sanitize maps a source name to something usable as one directory
// name.
func sanitize(source string) string {
	mapped := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		default:
			return '-'
		}
	}, source)
	return strings.Trim(mapped, "-")
}
