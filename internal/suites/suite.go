// Package suites holds the suites a run can choose from and decides
// which tests belong to each one. A suite only referenced as a parent
// still comes into being.
package suites

import "time"

// Suite is a named selection of tests. Its json tags describe what
// kit-ci writes, not what it reads.
type Suite struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Parents are the suites this one contributes its tests to.
	Parents []string `json:"parents,omitempty"`
	// Qualifiers are CEL expressions; any of them accepting a test
	// includes it.
	Qualifiers []string `json:"qualifiers,omitempty"`
	// Parallelism is how many of its tests may run at once. Zero
	// leaves the decision to whoever runs the suite.
	Parallelism int `json:"parallelism,omitempty"`
	// TestTimeout bounds the suite's tests.
	TestTimeout time.Duration `json:"testTimeout,omitempty"`
}
