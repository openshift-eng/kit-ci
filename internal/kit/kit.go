// Package kit is kit-ci's contract with the kit daemon: the label
// that names a group execution's clusters, and the sweep that
// retires them when the group returns.
package kit

// RunIDLabel is the label a group execution's clusters carry: its
// run id, the KIT_CI_RUN_ID the tests see. kit-ci's domain, not the
// daemon's reserved one.
const RunIDLabel = "kitci.openshift.io/run-id"

// LabelsFor is the KIT_CI_CLUSTER_LABELS value of a run id: the
// comma-separated pairs a test's cluster carries verbatim.
func LabelsFor(runID string) string {
	return RunIDLabel + "=" + runID
}

// SelectorFor matches the clusters a run id claims: how the sweep
// lists what it retires.
func SelectorFor(runID string) string {
	return RunIDLabel + "=" + runID
}
