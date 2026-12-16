package junit

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/model"
)

// stamped builds one result with everything said, for the tests that
// check what a report records.
func stamped(status model.Status, fatal bool) model.Result {
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 16, 10, 0, 1, 0, time.UTC)
	return model.Result{
		Name:      "a-test",
		Status:    status,
		Fatal:     fatal,
		Duration:  1500 * time.Millisecond,
		StartTime: &start,
		EndTime:   &end,
		Output:    "what the test wrote",
		Error:     "boom",
		Group:     "the-group",
		Source:    "the-source",
	}
}

func TestBuildCountsAndRecords(t *testing.T) {
	built := Build("suite/of-tests", Meta{
		Version:    "v1",
		Release:    "quay.test/ocp:fake",
		FeatureSet: "TechPreviewNoUpgrade",
		Duration:   90 * time.Second,
		Sources: map[string]Source{"the-source": {
			Image:  "machine-config-operator",
			Binary: "machine-config-tests-ext",
			URL:    "https://github.com/openshift/machine-config-operator",
			Commit: "e9c9c32",
		}},
	}, []model.Result{
		stamped(model.StatusPassed, true),
		stamped(model.StatusFailed, true),
		stamped(model.StatusFailed, false),
		stamped(model.StatusSkipped, true),
	})

	assert.Equal(t, "suite/of-tests", built.Name)
	assert.Equal(t, uint(4), built.NumTests)
	assert.Equal(t, uint(1), built.NumSkipped)
	assert.Equal(t, uint(2), built.NumFailed)
	assert.Equal(t, 90.0, built.Duration, "the suite's time is the run's, not its tests' summed: groups run at once")
	require.Len(t, built.TestCases, 4)

	require.Len(t, built.Properties, 3)
	assert.Equal(t, "kit-ci-version", built.Properties[0].Name)
	assert.Equal(t, "v1", built.Properties[0].Value)
	assert.Equal(t, "release", built.Properties[1].Name)
	assert.Equal(t, "quay.test/ocp:fake", built.Properties[1].Value)
	assert.Equal(t, "feature-set", built.Properties[2].Name)

	passed := built.TestCases[0]
	assert.Equal(t, "a-test", passed.Name)
	assert.Equal(t, 1.5, passed.Duration)
	assert.Equal(t, "2026-12-16T10:00:00Z", passed.StartTime)
	assert.Equal(t, "2026-12-16T10:00:01Z", passed.EndTime)
	assert.Equal(t, "blocking", passed.Lifecycle)
	assert.Equal(t, "machine-config-operator", passed.SourceImage)
	assert.Equal(t, "machine-config-tests-ext", passed.SourceBinary)
	assert.Equal(t, "https://github.com/openshift/machine-config-operator", passed.SourceURL)
	assert.Equal(t, "e9c9c32", passed.SourceCommit)
	assert.Nil(t, passed.SkipMessage)
	assert.Nil(t, passed.FailureOutput)
	assert.Empty(t, passed.SystemOut, "a pass has nothing to explain")

	// Every attribute is also a property, the way openshift-tests
	// writes them, and the group is kit-ci's own.
	properties := map[string]string{}
	for _, property := range passed.Properties {
		properties[property.Name] = property.Value
	}
	assert.Equal(t, map[string]string{
		"source-image":  "machine-config-operator",
		"source-binary": "machine-config-tests-ext",
		"source-url":    "https://github.com/openshift/machine-config-operator",
		"source-commit": "e9c9c32",
		"lifecycle":     "blocking",
		"start-time":    "2026-12-16T10:00:00Z",
		"end-time":      "2026-12-16T10:00:01Z",
		"group":         "the-group",
	}, properties)

	failed := built.TestCases[1]
	require.NotNil(t, failed.FailureOutput)
	assert.Equal(t, "boom", failed.FailureOutput.Output)
	assert.Equal(t, "what the test wrote", failed.SystemOut)

	informing := built.TestCases[2]
	require.NotNil(t, informing.FailureOutput)
	assert.Contains(t, informing.FailureOutput.Output, "*** NON-BLOCKING FAILURE",
		"a failure that does not block is prefixed as such, the way openshift-tests says it")
	assert.Equal(t, "informing", informing.Lifecycle)

	skipped := built.TestCases[3]
	require.NotNil(t, skipped.SkipMessage)
	assert.Equal(t, "what the test wrote", skipped.SkipMessage.Message)
}

// Nothing the run never said is said in the report either.
func TestBuildOmitsWhatItWasNotTold(t *testing.T) {
	built := Build("suite/of-tests", Meta{}, []model.Result{
		{Name: "a-test", Status: model.StatusPassed, Fatal: true},
	})

	assert.Empty(t, built.Properties, "no metadata said, no properties written")
	passed := built.TestCases[0]
	assert.Empty(t, passed.StartTime)
	assert.Empty(t, passed.EndTime)
	assert.Empty(t, passed.SourceImage)
	require.Len(t, passed.Properties, 1, "only the lifecycle is always said")
	assert.Equal(t, "lifecycle", passed.Properties[0].Name)
}

func TestWriteNamesAndWrites(t *testing.T) {
	suite := Build("openshift/machine-config-operator/integration", Meta{Version: "v1"},
		[]model.Result{{
			Name:   "a-test",
			Status: model.StatusFailed,
			Fatal:  true,
			Error:  "boom",
			Output: "\x1b[31mred ruin\x1b[0m",
		}})

	dir := filepath.Join(t.TempDir(), "junit")
	stamp := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	path, err := Write(dir, suite, stamp)
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(dir, "junit_openshift-machine-config-operator-integration_20261216-100000.xml"),
		path, "slashes tamed for the file name, the run's stamp for uniqueness")

	written, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(written), "boom")
	assert.NotContains(t, string(written), "\x1b[", "the report is not decorated")
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0640), info.Mode().Perm())

	// What was written parses back: the point of the shape is being
	// read by someone else.
	var read TestSuite
	require.NoError(t, xml.Unmarshal(written, &read))
	assert.Equal(t, suite.Name, read.Name)
	require.Len(t, read.TestCases, 1)
	assert.Equal(t, "a-test", read.TestCases[0].Name)
}
