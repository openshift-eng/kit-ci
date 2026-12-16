package model

import "time"

// Status is the outcome of one test.
type Status string

const (
	StatusPassed  Status = "passed"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)

// Result is the outcome of one test, whatever ran it.
type Result struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	// Fatal says a failure of this test fails the run.
	Fatal     bool          `json:"fatal"`
	Duration  time.Duration `json:"duration"`
	StartTime *time.Time    `json:"startTime,omitempty"`
	EndTime   *time.Time    `json:"endTime,omitempty"`
	Output    string        `json:"output,omitempty"`
	Error     string        `json:"error,omitempty"`
	Group     string        `json:"group,omitempty"`
	Source    string        `json:"source,omitempty"`
}

// IsFatal says whether this result is a failure that fails the run.
func (r Result) IsFatal() bool {
	return r.Status == StatusFailed && r.Fatal
}
