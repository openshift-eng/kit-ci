// Package ote speaks the openshift-tests-extension interface: it asks
// a test binary what it is and which tests it advertises. It is
// kit-ci's provider for extension binaries; another kind of test is
// another provider, with an interface of its own.
//
// What the interface dictates is in wire.go, private and json-tagged.
// What kit-ci keeps is here, and owes the interface nothing.
package ote

import (
	"fmt"

	"github.com/openshift-eng/kit-ci/internal/suites"
)

// Extension is a test binary and what it says about itself.
type Extension struct {
	// Binary is the local executable.
	Binary string
	// Source names where the binary came from, as configured.
	Source string
	// APIVersion is the version of the extension interface it speaks.
	APIVersion string
	// Component is what it tests.
	Component Component
	// Commit and SourceURL say what it was built from, when it says.
	Commit    string
	SourceURL string
	// Suites are the suites it declares, ready to go into a
	// catalogue next to the ones the configuration declares.
	Suites []suites.Suite
}

// Component identifies what an extension tests.
type Component struct {
	Product string
	// Kind is "payload" for extensions shipped in a release.
	Kind string
	Name string
}

// String renders the component the way extension sources name it:
// product:kind:name.
func (c Component) String() string {
	return fmt.Sprintf("%s:%s:%s", c.Product, c.Kind, c.Name)
}
