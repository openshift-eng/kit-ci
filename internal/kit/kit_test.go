package kit

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The label is the whole cross-repo contract: as a pair it tells a
// test what its clusters carry, as a selector it tells the daemon
// what to retire.
func TestTheRunIDLabelRoundTrips(t *testing.T) {
	assert.Equal(t, "kitci.openshift.io/run-id=r1", LabelsFor("r1"),
		"KIT_CI_CLUSTER_LABELS is pairs, carried verbatim")
	assert.Equal(t, "kitci.openshift.io/run-id=r1", SelectorFor("r1"),
		"the sweep lists through the same pair")
}
