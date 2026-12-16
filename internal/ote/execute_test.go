package ote

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/payload"
	"github.com/openshift-eng/kit-ci/internal/runner"
)

// extension answers the whole interface, the way a real one does, and
// says in its output what it was invoked with and where it was told
// to put its artifacts.
const extension = `
case "$1" in
info)
	echo '{"apiVersion":"v1.1","component":{"product":"openshift","type":"payload","name":"fake"}}'
	;;
list)
	echo '{"name":"fake-passes","lifecycle":"blocking"}'
	echo '{"name":"fake-fails","lifecycle":"informing"}'
	;;
run-test)
	echo "{\"name\":\"fake-passes\",\"lifecycle\":\"blocking\",\"duration\":1,\"result\":\"passed\",\"startTime\":\"2026-12-16 10:00:00.000000 UTC\",\"endTime\":\"2026-12-16 10:00:01.000000 UTC\",\"output\":\"args: $* at $ARTIFACT_DIR kit:$KIT_CI_RUN_ID labels:$KIT_CI_CLUSTER_LABELS shared:$KIT_CI_ARTIFACT_DIR pulled:$KIT_CI_PULL_SECRET release:$KIT_CI_RELEASE_IMAGE features:$KIT_CI_FEATURE_SET\"}"
	echo "{\"name\":\"fake-fails\",\"lifecycle\":\"informing\",\"duration\":2,\"result\":\"failed\",\"error\":\"boom\"}"
	exit 1
	;;
esac
`

func discovered(t *testing.T, path string) *Discovered {
	t.Helper()
	found, err := Discover(context.Background(), Command{}, binaries(path))
	require.NoError(t, err)
	return found
}

// discoveredExtension runs one suite end to end against a script that
// behaves like an extension: discovery, execution, results.
func TestExecuteRunsASuite(t *testing.T) {
	found := discovered(t, script(t, extension))

	results, err := NewExecutor(Command{}, found, RunEnv{}).Execute(context.Background(), found.Tests,
		runner.Execution{Parallelism: 2, Timeout: 5 * time.Minute, ArtifactDir: "/artifacts"})
	require.NoError(t, err, "a non-zero exit is how the command reports failed tests")
	require.Len(t, results, 2)

	passes, fails := results[0], results[1]
	assert.Equal(t, "fake-passes", passes.Name)
	assert.Equal(t, model.StatusPassed, passes.Status)
	assert.True(t, passes.Fatal, `the interface's "blocking" is fatal`)
	assert.Equal(t, time.Second, passes.Duration, "the timestamps say how long, whatever unit duration is in")
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 16, 10, 0, 1, 0, time.UTC)
	assert.Equal(t, &start, passes.StartTime, "when the test ran is read, the dbtime format")
	assert.Equal(t, &end, passes.EndTime)
	assert.Equal(t, "openshift:payload:fake", passes.Source,
		"the source is the executor's stamp, what chose the binary")

	assert.Equal(t, "fake-fails", fails.Name)
	assert.Equal(t, model.StatusFailed, fails.Status)
	assert.Equal(t, "boom", fails.Error)
	assert.Equal(t, 2*time.Millisecond, fails.Duration, "with no timestamps, duration is milliseconds")
	assert.Nil(t, fails.StartTime, "what the extension never said stays unsaid")
	assert.False(t, fails.IsFatal(), "an informing failure does not block the run")
}

// The concurrency and the timeout are the suite's words, said out
// loud: the command's own default is ten, which is a lot to do to a
// cluster nobody asked. The artifact directory is spelled all three
// ways consumers read it, and the kit-ci contract — the group's own
// directory, the run id, the labels its clusters carry, the pinned
// release and pull secret — is said whenever there is a run to say
// it of.
func TestExecuteSaysTheSuiteOutOfLoud(t *testing.T) {
	found := discovered(t, script(t, extension))

	results, err := NewExecutor(Command{}, found, RunEnv{PullSecret: "/secret/pull-secret", Release: "quay.test/ocp:fake", FeatureSet: "TechPreviewNoUpgrade"}).Execute(context.Background(), found.Tests,
		runner.Execution{Parallelism: 2, Timeout: 5 * time.Minute, ArtifactDir: "/artifacts", RunID: "r1"})
	require.NoError(t, err)

	output := results[0].Output
	assert.Contains(t, output, "pulled:/secret/pull-secret", "the pinned pull secret is passed through")
	assert.Contains(t, output, "release:quay.test/ocp:fake", "the release under test is passed through")
	assert.Contains(t, output, "features:TechPreviewNoUpgrade", "the pinned feature set is passed through")
	assert.Contains(t, output, "-c 2")
	assert.Contains(t, output, "--timeout 5m0s")
	assert.Contains(t, output, "/artifacts/openshift-payload-fake",
		"the artifact dir is per invocation, under the suite's, named after the source")
	assert.Contains(t, output, "kit:r1", "the execution's id is said")
	assert.Contains(t, output, "labels:kitci.openshift.io/run-id=r1",
		"the cluster labels are pre-formed, carried verbatim")
	assert.Contains(t, output, "shared:/artifacts", "KIT_CI_ARTIFACT_DIR is the group's own directory")
}

// A suite reaching several extensions is several invocations, and
// they run one after another.
func TestExecuteSplitsASuiteByExtension(t *testing.T) {
	first := script(t, extension)
	second := script(t, strings.ReplaceAll(extension, "fake", "other"))

	foundOne := discovered(t, first)
	foundTwo, err := Discover(context.Background(), Command{}, binaries(second))
	require.NoError(t, err)
	foundOne.Extensions = append(foundOne.Extensions, foundTwo.Extensions...)
	foundOne.Tests = append(foundOne.Tests, foundTwo.Tests...)

	executor := NewExecutor(Command{}, foundOne, RunEnv{})
	results, err := executor.Execute(context.Background(), foundOne.Tests,
		runner.Execution{Parallelism: 1, ArtifactDir: "/artifacts"})
	require.NoError(t, err)
	assert.Len(t, results, 4)
}

// A killed invocation keeps the results it had written and says it
// was killed: a timeout must neither discard the tests that finished
// nor pass for a finished suite. The sleep stands for the test that
// never ends.
const hanging = `
case "$1" in
info)
	echo '{"apiVersion":"v1.1","component":{"product":"openshift","type":"payload","name":"fake"}}'
	;;
list)
	echo '{"name":"fake-passes","lifecycle":"blocking"}'
	;;
run-test)
	echo '{"name":"fake-passes","lifecycle":"blocking","duration":1,"result":"passed"}'
	sleep 30
	;;
esac
`

func TestExecuteKeepsResultsWhenKilled(t *testing.T) {
	found := discovered(t, script(t, hanging))

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	results, err := NewExecutor(Command{}, found, RunEnv{}).Execute(ctx, found.Tests,
		runner.Execution{Parallelism: 1, ArtifactDir: "/artifacts"})
	require.ErrorContains(t, err, "context deadline exceeded")
	require.Len(t, results, 1, "the result written before the kill survives")
	assert.Equal(t, "fake-passes", results[0].Name)
}

func TestExecuteRejectsATestItCannotRun(t *testing.T) {
	found := discovered(t, script(t, extension))

	_, err := NewExecutor(Command{}, found, RunEnv{}).Execute(context.Background(),
		[]model.Test{{Name: "stray", Source: "openshift:payload:nobody"}},
		runner.Execution{Parallelism: 1})
	assert.ErrorContains(t, err, `no test binary provides the tests of "openshift:payload:nobody"`)
}

// Whatever an invocation writes that is not a result — log lines,
// stray JSON from a client library inside the extension — is skipped
// rather than argued with. The exchange goes through Execute, the way
// a real one does.
const noisy = `
case "$1" in
info)
	echo '{"apiVersion":"v1.1","component":{"product":"openshift","type":"payload","name":"fake"}}'
	;;
list)
	echo '{"name":"fake-passes","lifecycle":"blocking"}'
	echo '{"name":"fake-skips","lifecycle":"blocking"}'
	;;
run-test)
	echo "I1204 running the tests"
	echo '{"name":"fake-passes","lifecycle":"blocking","duration":1,"result":"passed"}'
	echo '{"level":"info","msg":"etcd is configured"}'
	echo "not json at all"
	echo '{"result":"no name"}'
	echo '{"name":"fake-skips","lifecycle":"blocking","duration":2,"result":"skipped"}'
	;;
esac
`

func TestExecuteSkipsTheNoise(t *testing.T) {
	found := discovered(t, script(t, noisy))

	results, err := NewExecutor(Command{}, found, RunEnv{}).Execute(context.Background(), found.Tests,
		runner.Execution{Parallelism: 1, ArtifactDir: "/artifacts"})
	require.NoError(t, err)

	require.Len(t, results, 2, "only the two results are real; the rest is somebody talking")
	assert.Equal(t, "fake-passes", results[0].Name)
	assert.Equal(t, "fake-skips", results[1].Name)
	assert.Equal(t, model.StatusSkipped, results[1].Status)
}

// An extension writes the duration in milliseconds from one path and
// in nanoseconds from the other, so a test is as long as its
// timestamps say: 74 seconds either way.
const units = `
case "$1" in
info)
	echo '{"apiVersion":"v1.1","component":{"product":"openshift","type":"payload","name":"fake"}}'
	;;
list)
	echo '{"name":"in-milliseconds","lifecycle":"blocking"}'
	echo '{"name":"in-nanoseconds","lifecycle":"blocking"}'
	;;
run-test)
	echo '{"name":"in-milliseconds","lifecycle":"blocking","duration":74000,"result":"passed","startTime":"2026-12-16 08:59:09.000000 UTC","endTime":"2026-12-16 09:00:23.000000 UTC"}'
	echo '{"name":"in-nanoseconds","lifecycle":"blocking","duration":74000000000,"result":"passed","startTime":"2026-12-16 08:59:09.000000 UTC","endTime":"2026-12-16 09:00:23.000000 UTC"}'
	;;
esac
`

func TestExecuteTimesATestByItsTimestamps(t *testing.T) {
	found := discovered(t, script(t, units))

	results, err := NewExecutor(Command{}, found, RunEnv{}).Execute(context.Background(), found.Tests,
		runner.Execution{Parallelism: 1, ArtifactDir: "/artifacts"})
	require.NoError(t, err)

	require.Len(t, results, 2)
	assert.Equal(t, 74*time.Second, results[0].Duration)
	assert.Equal(t, 74*time.Second, results[1].Duration)
}

// A timestamp nobody can read reads as no time at all: it must not
// cost the result it came with.
const mistimed = `
case "$1" in
info)
	echo '{"apiVersion":"v1.1","component":{"product":"openshift","type":"payload","name":"fake"}}'
	;;
list)
	echo '{"name":"fake-passes","lifecycle":"blocking"}'
	;;
run-test)
	echo '{"name":"fake-passes","lifecycle":"blocking","duration":1,"result":"passed","startTime":"whenever","endTime":"later"}'
	;;
esac
`

func TestExecuteKeepsAResultWithUnreadableTimestamps(t *testing.T) {
	found := discovered(t, script(t, mistimed))

	results, err := NewExecutor(Command{}, found, RunEnv{}).Execute(context.Background(), found.Tests,
		runner.Execution{Parallelism: 1, ArtifactDir: "/artifacts"})
	require.NoError(t, err)

	require.Len(t, results, 1, "the result survives its own timestamps")
	assert.Nil(t, results[0].StartTime)
	assert.Nil(t, results[0].EndTime)
}

func binaries(paths ...string) []payload.Binary {
	out := make([]payload.Binary, 0, len(paths))
	for _, path := range paths {
		out = append(out, payload.Binary{Source: path, Path: path})
	}
	return out
}
