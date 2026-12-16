// Package junit writes the results of a run as a JUnit XML report, in
// the shape openshift-tests writes.
package junit

import "encoding/xml"

// TestSuite is the report of a run: a flat suite, as openshift-tests'.
type TestSuite struct {
	XMLName xml.Name `xml:"testsuite"`

	Name       string               `xml:"name,attr"`
	NumTests   uint                 `xml:"tests,attr"`
	NumSkipped uint                 `xml:"skipped,attr"`
	NumFailed  uint                 `xml:"failures,attr"`
	Duration   float64              `xml:"time,attr"`
	Properties []*TestSuiteProperty `xml:"properties>property,omitempty"`
	TestCases  []*TestCase          `xml:"testcase"`
}

// TestSuiteProperty is a name and a value the suite records.
type TestSuiteProperty struct {
	XMLName xml.Name `xml:"property"`

	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// TestCase is the result of one test.
type TestCase struct {
	XMLName xml.Name `xml:"testcase"`

	Name string `xml:"name,attr"`
	// Duration is in seconds.
	Duration float64 `xml:"time,attr"`
	// StartTime and EndTime are RFC 3339, in UTC.
	StartTime string `xml:"start-time,attr,omitempty"`
	EndTime   string `xml:"end-time,attr,omitempty"`
	// Lifecycle is "blocking" or "informing".
	Lifecycle    string `xml:"lifecycle,attr,omitempty"`
	SourceImage  string `xml:"source-image,attr,omitempty"`
	SourceBinary string `xml:"source-binary,attr,omitempty"`
	SourceURL    string `xml:"source-url,attr,omitempty"`
	SourceCommit string `xml:"source-commit,attr,omitempty"`

	Properties    []*TestCaseProperty `xml:"properties>property,omitempty"`
	SkipMessage   *SkipMessage        `xml:"skipped"`
	FailureOutput *FailureOutput      `xml:"failure"`
	SystemOut     string              `xml:"system-out,omitempty"`
}

// TestCaseProperty is a name and a value the test case records.
type TestCaseProperty struct {
	XMLName xml.Name `xml:"property"`

	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// SkipMessage is why a test was skipped.
type SkipMessage struct {
	XMLName xml.Name `xml:"skipped"`

	Message string `xml:"message,attr,omitempty"`
}

// FailureOutput is why a test failed.
type FailureOutput struct {
	XMLName xml.Name `xml:"failure"`

	Output string `xml:",chardata"`
}
