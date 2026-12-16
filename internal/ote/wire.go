package ote

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Everything the extension interface dictates lives here, and nothing
// else does: these types are the shape of what an extension writes,
// and change when it does. The model they are read into is free to be
// whatever kit-ci needs.

// identity is what the info command writes.
type identity struct {
	APIVersion string      `json:"apiVersion"`
	Component  component   `json:"component"`
	Source     wireSource  `json:"source"`
	Suites     []wireSuite `json:"suites"`
}

// wireSource is what an extension was built from.
type wireSource struct {
	Commit    string `json:"commit"`
	SourceURL string `json:"source_url"`
}

type component struct {
	Product string `json:"product"`
	// The wire format spells the kind "type".
	Kind string `json:"type"`
	Name string `json:"name"`
}

// wireSuite is a suite as an extension declares it.
type wireSuite struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Parents     []string `json:"parents"`
	Qualifiers  []string `json:"qualifiers"`
	Parallelism int      `json:"parallelism"`
	// TestTimeout is a number of nanoseconds, unlike a test's own
	// timeout, which is a duration string.
	TestTimeout time.Duration `json:"testTimeout"`
}

// spec is a test as the list command writes it; every field a
// qualifier can read is taken.
type spec struct {
	Name          string            `json:"name"`
	OriginalName  string            `json:"originalName"`
	Source        string            `json:"source"`
	Labels        labels            `json:"labels"`
	Tags          map[string]string `json:"tags"`
	CodeLocations []string          `json:"codeLocations"`
	Resources     resources         `json:"resources"`
}

type resources struct {
	// Timeout is a duration string, unlike the suite timeout, which
	// is a number of nanoseconds.
	Timeout string `json:"timeout"`
}

// labels decodes both shapes a label set appears in: an object keyed
// by label, or an array.
type labels []string

func (l *labels) UnmarshalJSON(data []byte) error {
	var array []string
	if err := json.Unmarshal(data, &array); err == nil {
		*l = array
		return nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return fmt.Errorf("labels are neither a list nor an object: %s", data)
	}
	*l = make([]string, 0, len(object))
	for label := range object {
		*l = append(*l, label)
	}
	return nil
}

// wireResult is one line of run-test output.
type wireResult struct {
	Name      string `json:"name"`
	Lifecycle string `json:"lifecycle"`
	// Duration is milliseconds in the interface, but the ginkgo runner
	// that spawns a process per test writes nanoseconds.
	Duration  int64     `json:"duration"`
	StartTime *wireTime `json:"startTime"`
	EndTime   *wireTime `json:"endTime"`
	Result    string    `json:"result"`
	Output    string    `json:"output"`
	Error     string    `json:"error,omitempty"`
}

// elapsed is how long the test ran. The timestamps say it with no
// unit to get wrong; Duration is the fallback.
func (r wireResult) elapsed() time.Duration {
	start, end := r.StartTime.orNil(), r.EndTime.orNil()
	if start != nil && end != nil {
		return end.Sub(*start)
	}
	return time.Duration(r.Duration) * time.Millisecond
}

// dbtime is the timestamp layout of the extension interface.
const dbtime = "2006-01-02 15:04:05.000000 UTC"

// wireTime is a timestamp as run-test writes it. One that cannot be
// read reads as no time, so it never costs the result it came with.
type wireTime struct {
	time.Time
}

func (t *wireTime) UnmarshalJSON(data []byte) error {
	parsed, err := time.Parse(dbtime, strings.Trim(string(data), `"`))
	if err != nil {
		return nil
	}
	t.Time = parsed
	return nil
}

// orNil is the time, or nil when the extension said none.
func (t *wireTime) orNil() *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	read := t.Time
	return &read
}
