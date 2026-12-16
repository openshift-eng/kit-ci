package junit

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/naming"
)

// Source is where the tests of a component come from.
type Source struct {
	Image  string
	Binary string
	URL    string
	Commit string
}

// Meta is what a report records about the run.
type Meta struct {
	Version    string
	Release    string
	FeatureSet string
	// Duration is how long the run took, not the sum of its tests: a
	// run runs its groups at once.
	Duration time.Duration
	// Sources says where the tests came from, by the source of each
	// result.
	Sources map[string]Source
}

// Build turns the results of a run into a test suite. Counts are
// computed here.
func Build(name string, meta Meta, results []model.Result) *TestSuite {
	built := &TestSuite{
		Name:       name,
		Duration:   roundMillis(meta.Duration.Seconds()),
		Properties: suiteProperties(meta),
	}
	for _, result := range results {
		built.NumTests++
		var testCase *TestCase
		switch result.Status {
		case model.StatusPassed:
			testCase = passedCase(result)
		case model.StatusSkipped:
			built.NumSkipped++
			testCase = skippedCase(result)
		default:
			built.NumFailed++
			testCase = failedCase(result)
		}
		stamp(testCase, result, meta.Sources[result.Source])
		built.TestCases = append(built.TestCases, testCase)
	}
	return built
}

// Write writes the suite under dir as junit_<suite>_<stamp>.xml and
// returns the path.
func Write(dir string, suite *TestSuite, stamp time.Time) (string, error) {
	out, err := xml.MarshalIndent(suite, "", "    ")
	if err != nil {
		return "", fmt.Errorf("marshalling the report of %s: %w", suite.Name, err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	path := filepath.Join(dir,
		fmt.Sprintf("junit_%s_%s.xml", naming.Sanitize(suite.Name), stamp.UTC().Format("20060102-150405")))
	if err := os.WriteFile(path, stripANSI(out), 0640); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}
	return path, nil
}

func passedCase(result model.Result) *TestCase {
	return &TestCase{
		Name:     result.Name,
		Duration: seconds(result),
	}
}

// failedCase prefixes a failure that does not block the run, as
// openshift-tests does.
func failedCase(result model.Result) *TestCase {
	failure := result.Error
	if !result.Fatal {
		failure = fmt.Sprintf("*** NON-BLOCKING FAILURE: This test failure is not considered terminal because its lifecycle is 'informing' and will not prevent the overall suite from passing.\n\n%s", failure)
	}
	return &TestCase{
		Name:          result.Name,
		Duration:      seconds(result),
		FailureOutput: &FailureOutput{Output: failure},
		SystemOut:     result.Output,
	}
}

func skippedCase(result model.Result) *TestCase {
	message := result.Output
	if message == "" {
		message = result.Error
	}
	return &TestCase{
		Name:        result.Name,
		Duration:    seconds(result),
		SkipMessage: &SkipMessage{Message: strings.TrimSpace(message)},
		SystemOut:   result.Output,
	}
}

// stamp records where and when the test ran, as attributes and as
// properties, the way openshift-tests does.
func stamp(testCase *TestCase, result model.Result, source Source) {
	testCase.SourceImage = source.Image
	testCase.SourceBinary = source.Binary
	testCase.SourceURL = source.URL
	testCase.SourceCommit = source.Commit
	testCase.Lifecycle = "blocking"
	if !result.Fatal {
		testCase.Lifecycle = "informing"
	}
	if result.StartTime != nil {
		testCase.StartTime = result.StartTime.UTC().Format(time.RFC3339)
	}
	if result.EndTime != nil {
		testCase.EndTime = result.EndTime.UTC().Format(time.RFC3339)
	}

	for _, property := range []TestCaseProperty{
		{Name: "source-image", Value: testCase.SourceImage},
		{Name: "source-binary", Value: testCase.SourceBinary},
		{Name: "source-url", Value: testCase.SourceURL},
		{Name: "source-commit", Value: testCase.SourceCommit},
		{Name: "lifecycle", Value: testCase.Lifecycle},
		{Name: "start-time", Value: testCase.StartTime},
		{Name: "end-time", Value: testCase.EndTime},
		{Name: "group", Value: result.Group},
	} {
		if property.Value != "" {
			testCase.Properties = append(testCase.Properties, &property)
		}
	}
}

func suiteProperties(meta Meta) []*TestSuiteProperty {
	var properties []*TestSuiteProperty
	add := func(name, value string) {
		if value != "" {
			properties = append(properties, &TestSuiteProperty{Name: name, Value: value})
		}
	}
	add("kit-ci-version", meta.Version)
	add("release", meta.Release)
	add("feature-set", meta.FeatureSet)
	return properties
}

// seconds is the duration rounded to the millisecond.
func seconds(result model.Result) float64 {
	return roundMillis(result.Duration.Seconds())
}

func roundMillis(seconds float64) float64 {
	return float64(int(seconds*1000)) / 1000
}

// ansiRegex matches ANSI control sequences, as in openshift-tests.
var ansiRegex = regexp.MustCompile("[\u001B\u009B][[\\]()#;?]*(?:(?:(?:[a-zA-Z\\d]*(?:;[a-zA-Z\\d]*)*)?\u0007)|(?:(?:\\d{1,4}(?:;\\d{0,4})*)?[\\dA-PRZcf-ntqry=><~]))")

func stripANSI(out []byte) []byte {
	return ansiRegex.ReplaceAll(out, []byte(""))
}
