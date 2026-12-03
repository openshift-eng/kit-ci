// Package suites holds the suites a run can choose from and decides
// which tests belong to each one. Suites are declared by whoever
// provides the tests; a suite that is only referenced as a parent
// still comes into being, which is how a component joins an aggregate
// without anybody having to declare the aggregate first.
package suites

import "time"

// Suite is a named selection of tests. Its json tags describe what
// kit-ci writes out, not what it reads: a suite an extension declares
// is read into the extension package's own types first, so that
// shape and this one are free to drift apart.
type Suite struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Parents are the suites this one contributes its tests to.
	Parents []string `json:"parents,omitempty"`
	// Qualifiers are CEL expressions over a test. A test belongs to
	// the suite when any of them accepts it, which is also how the
	// extension interface reads them.
	Qualifiers []string `json:"qualifiers,omitempty"`
	// Parallelism is how many of its tests may run at once. Zero
	// leaves the decision to whoever runs the suite.
	Parallelism int `json:"parallelism,omitempty"`
	// TestTimeout bounds the suite's tests.
	TestTimeout time.Duration `json:"testTimeout,omitempty"`
}
