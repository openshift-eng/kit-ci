package ote

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/payload"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

// answers is a Runner replying with canned output, keyed by the
// command it is asked to run, and recording what it was asked.
type answers struct {
	info  map[string]string
	list  map[string]string
	fail  map[string]error
	asked []string
}

func (a *answers) Run(_ context.Context, binary string, args, env []string) ([]byte, error) {
	call := binary + " " + strings.Join(args, " ")
	a.asked = append(a.asked, call)
	if err, failing := a.fail[args[0]]; failing {
		return nil, err
	}
	if args[0] == "info" {
		return []byte(a.info[binary]), nil
	}
	return []byte(a.list[binary]), nil
}

const mcoInfo = `{
    "apiVersion": "v1.1",
    "source": {"commit": "c258b4e", "build_date": "2025-09-25T14:58:25Z", "source_url": "https://github.com/openshift/machine-config-operator"},
    "component": {"product": "openshift", "type": "payload", "name": "machine-config-operator"},
    "suites": [
        {
            "name": "openshift/machine-config-operator/disruptive",
            "parents": ["openshift/disruptive"],
            "qualifiers": ["name.contains(\"[Suite:openshift/machine-config-operator/disruptive\")"],
            "testTimeout": 7200000000000
        }
    ]
}`

// The shape a real extension writes: labels as an object, isolation
// present but empty, no per-test timeout.
const mcoList = `{"name":"[sig-mco][Serial] MCO ocb builds an image","labels":{},"resources":{"isolation":{}},"source":"openshift:payload:machine-config-operator","lifecycle":"blocking","environmentSelector":{}}
{"name":"[sig-mco] MCO degrades on bad input","labels":{"slow":{}},"resources":{"isolation":{"conflict":["machine-config"]},"timeout":"45m"},"lifecycle":"informing","environmentSelector":{"exclude":"platform == \"aws\""}}`

func mco() (*answers, payload.Binary) {
	binary := payload.Binary{Source: "machine-config-operator", Path: "/cache/machine-config-tests-ext"}
	return &answers{
		info: map[string]string{binary.Path: mcoInfo},
		list: map[string]string{binary.Path: mcoList},
	}, binary
}

func TestInfo(t *testing.T) {
	run, binary := mco()

	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)

	assert.Equal(t, "v1.1", extension.APIVersion)
	assert.Equal(t, Component{Product: "openshift", Kind: "payload", Name: "machine-config-operator"},
		extension.Component)
	assert.Equal(t, "openshift:payload:machine-config-operator", extension.Component.String())
	assert.Equal(t, binary.Path, extension.Binary)
	assert.Equal(t, binary.Source, extension.Source)
	assert.Equal(t, "c258b4e", extension.Commit)
	assert.Equal(t, "https://github.com/openshift/machine-config-operator", extension.SourceURL)

	require.Len(t, extension.Suites, 1)
	assert.Equal(t, 2*time.Hour, extension.Suites[0].TestTimeout,
		"a suite timeout is a number of nanoseconds on the wire")
	assert.Equal(t, []string{"openshift/disruptive"}, extension.Suites[0].Parents)
}

// Everything a suite qualifier can read has to survive the trip,
// whether kit-ci itself looks at it or not.
func TestListCarriesEverythingAQualifierReads(t *testing.T) {
	run, binary := mco()
	run.list[binary.Path] = `{"name":"a test","originalName":"the old name",` +
		`"source":"openshift:payload:machine-config-operator",` +
		`"labels":{"Platform:aws":{}},"tags":{"kit":"true","owner":"mco"},` +
		`"codeLocations":["test/extended/mco.go:12"],"lifecycle":"blocking"}`
	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)

	tests, err := List(context.Background(), run, extension)
	require.NoError(t, err)
	require.Len(t, tests, 1)

	assert.Equal(t, "the old name", tests[0].OriginalName)
	assert.Equal(t, "openshift:payload:machine-config-operator", tests[0].Source)
	assert.Equal(t, []string{"Platform:aws"}, tests[0].Labels)
	assert.Equal(t, map[string]string{"kit": "true", "owner": "mco"}, tests[0].Tags)
	assert.Equal(t, []string{"test/extended/mco.go:12"}, tests[0].CodeLocations)
}

// A spec that does not name its own source belongs to the component
// that advertised it.
func TestListFallsBackToTheComponentAsSource(t *testing.T) {
	run, binary := mco()
	run.list[binary.Path] = `{"name":"a test","lifecycle":"blocking"}`
	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)

	tests, err := List(context.Background(), run, extension)
	require.NoError(t, err)
	assert.Equal(t, "openshift:payload:machine-config-operator", tests[0].Source)
}

// Extensions log to standard output before answering, so the JSON has
// to be found rather than assumed to start at the first byte.
func TestInfoIgnoresLogsBeforeTheAnswer(t *testing.T) {
	run, binary := mco()
	run.info[binary.Path] = "W1203 10:00:00 loading config\nI1203 10:00:00 ready\n" + mcoInfo

	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)
	assert.Equal(t, "machine-config-operator", extension.Component.Name)
}

// And what they log is full of braces. This is the real prologue of
// the machine-config extension: it announces an oc command whose
// jsonpath selector opens a brace long before the answer does.
func TestInfoIgnoresBracesInTheLogs(t *testing.T) {
	run, binary := mco()
	run.info[binary.Path] = `I1203 09:10:33.241196 2192865 client.go:717] Running 'oc --kubeconfig= get infrastructure cluster -o=jsonpath={.status.platformStatus.type}'
I1203 09:10:33.674460 2192865 client.go:726] Error running /home/user/bin/oc --kubeconfig= get infrastructure cluster -o=jsonpath={.status.platformStatus.type}:
Error from server (Forbidden): infrastructures.config.openshift.io "cluster" is forbidden
` + mcoInfo

	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)
	assert.Equal(t, "machine-config-operator", extension.Component.Name)
}

// Logging does not stop once the answer is out, either.
func TestInfoIgnoresLogsAfterTheAnswer(t *testing.T) {
	run, binary := mco()
	run.info[binary.Path] = mcoInfo + "\nI1203 09:10:34.112233 2192865 client.go:741] done\n"

	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)
	assert.Equal(t, "machine-config-operator", extension.Component.Name)
}

func TestInfoAcceptsAnIndentedAnswer(t *testing.T) {
	run, binary := mco()
	run.info[binary.Path] = "  " + mcoInfo

	_, err := Info(context.Background(), run, binary)
	require.NoError(t, err)
}

func TestInfoRejectsWhatIsNotAnExtension(t *testing.T) {
	binary := payload.Binary{Source: "some-component", Path: "/cache/not-an-extension"}

	t.Run("refuses to run", func(t *testing.T) {
		run := &answers{fail: map[string]error{"info": fmt.Errorf("exec format error")}}
		_, err := Info(context.Background(), run, binary)
		assert.ErrorContains(t, err, "some-component does not answer as a test extension")
	})

	t.Run("answers something else", func(t *testing.T) {
		run := &answers{info: map[string]string{binary.Path: "usage: some-component [options]\n"}}
		_, err := Info(context.Background(), run, binary)
		assert.ErrorContains(t, err, "does not identify itself")
	})

	t.Run("answers json without a component", func(t *testing.T) {
		run := &answers{info: map[string]string{binary.Path: `{"apiVersion": "v1.1"}`}}
		_, err := Info(context.Background(), run, binary)
		assert.ErrorContains(t, err, "reports no component")
	})
}

func TestList(t *testing.T) {
	run, binary := mco()
	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)

	tests, err := List(context.Background(), run, extension)
	require.NoError(t, err)
	require.Len(t, tests, 2)

	assert.Equal(t, model.Test{
		Name:   "[sig-mco][Serial] MCO ocb builds an image",
		Source: "openshift:payload:machine-config-operator",
		Labels: []string{},
	}, tests[0])

	assert.Equal(t, []string{"slow"}, tests[1].Labels, "a label set is an object on the wire")
	assert.Equal(t, 45*time.Minute, tests[1].Timeout, "a test timeout is a duration string")
}

func TestListIgnoresLogLines(t *testing.T) {
	run, binary := mco()
	run.list[binary.Path] = "I1203 building specs\n" + mcoList + "\nI1203 done\n"
	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)

	tests, err := List(context.Background(), run, extension)
	require.NoError(t, err)
	assert.Len(t, tests, 2)
}

func TestListErrors(t *testing.T) {
	run, binary := mco()
	extension, err := Info(context.Background(), run, binary)
	require.NoError(t, err)

	t.Run("nothing advertised", func(t *testing.T) {
		run.list[binary.Path] = "I1203 nothing to do\n"
		_, err := List(context.Background(), run, extension)
		assert.ErrorContains(t, err, "advertises no tests")
	})

	t.Run("unreadable test", func(t *testing.T) {
		run.list[binary.Path] = `{"name": "a test", "tags": ["not", "a", "map"]}`
		_, err := List(context.Background(), run, extension)
		assert.ErrorContains(t, err, "reading a test of openshift:payload:machine-config-operator")
	})

	t.Run("unreadable timeout", func(t *testing.T) {
		run.list[binary.Path] = `{"name": "a test", "resources": {"timeout": "half an hour"}}`
		_, err := List(context.Background(), run, extension)
		assert.ErrorContains(t, err, "unreadable timeout")
	})

}

func TestDiscover(t *testing.T) {
	run, binary := mco()

	found, err := Discover(context.Background(), run, []payload.Binary{binary})
	require.NoError(t, err)
	require.Len(t, found.Tests, 2)

	assert.Equal(t, []string{
		binary.Path + " info",
		binary.Path + " list -o jsonl",
	}, run.asked, "a binary is identified before it is asked for tests")

	assert.Equal(t, suites.Declaration{
		By:     "the extension openshift:payload:machine-config-operator",
		Suites: found.Extensions[0].Suites,
	}, found.Extensions[0].Declaration(), "an extension names itself when it declares its suites")
}

// Two sources advertising the same test name would make the report
// ambiguous, and it means the run was configured twice over.
func TestDiscoverRejectsRepeatedTests(t *testing.T) {
	run, first := mco()
	second := payload.Binary{Source: "a-copy", Path: "/cache/the-same-tests-ext"}
	run.info[second.Path] = strings.Replace(mcoInfo, `"name": "machine-config-operator"`, `"name": "mco-again"`, 1)
	run.list[second.Path] = mcoList

	_, err := Discover(context.Background(), run, []payload.Binary{first, second})
	require.Error(t, err)
	assert.ErrorContains(t, err, "both advertise the test")
	assert.ErrorContains(t, err, "openshift:payload:machine-config-operator")
	assert.ErrorContains(t, err, "openshift:payload:mco-again")
}
