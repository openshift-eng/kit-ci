package ote

import (
	"encoding/json"
	"fmt"
	"time"
)

// Everything the extension interface dictates lives here, and nothing
// else does: these types are the shape of what an extension writes,
// and change when it does. The model they are read into is free to be
// whatever kit-ci needs.

// identity is what the info command writes. Its "source" is the
// commit the extension was built from, and does not survive into the
// model.
type identity struct {
	APIVersion string      `json:"apiVersion"`
	Component  component   `json:"component"`
	Suites     []wireSuite `json:"suites"`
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
