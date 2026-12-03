// Package model holds what kit-ci knows about a test, whatever
// provides it. The fields mirror the variables a suite qualifier can
// read, so one expression means the same over a test from any
// provider. Everything else a provider knows about a test is read
// where it is used.
package model

import "time"

// Test is one test kit-ci can run.
type Test struct {
	Name string `json:"name"`
	// OriginalName is the name the test had before a provider
	// renamed it, when that happened.
	OriginalName string `json:"originalName,omitempty"`
	Source       string `json:"source"`
	// Tags are the key and value markers a test declares; qualifiers
	// read them, and most tests declare none.
	Tags          map[string]string `json:"tags,omitempty"`
	Labels        []string          `json:"labels,omitempty"`
	CodeLocations []string          `json:"codeLocations,omitempty"`
	// Timeout is what the test asks for, zero when the suite's budget
	// applies.
	Timeout time.Duration `json:"timeout,omitempty"`
}
