package payload

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The shapes the convention has to tell apart. They are shapes, not an
// inventory of components: a component that ever breaks the pattern is
// handled by declaring its path in the configuration, not by growing
// this table. Each case names the rule it exercises, so a change in
// behaviour says which rule it broke.
func TestIsCandidate(t *testing.T) {
	cases := []struct {
		file string
		want bool
		rule string
	}{
		{"/usr/bin/machine-config-tests-ext.gz", true, "the shape almost every component uses"},
		{"/machine-api-tests-ext.gz", true, "some ship at the filesystem root instead"},
		{"/cluster-control-plane-machine-set-operator-ext.gz", true, `-ext with no "tests" in the name`},
		{"/usr/bin/cluster-node-tuning-operator-test-ext.gz", true, `"test" in the singular`},
		{"/usr/bin/cluster-version-operator-tests.gz", true, `-tests with no "-ext"`},
		{"usr/bin/machine-config-tests-ext.gz", true, "the spelling a tar entry uses"},
		{"./machine-api-tests-ext.gz", true, "the other spelling a tar entry uses"},

		{"/usr/bin/oc", false, "a binary with no test suffix"},
		{"/usr/bin/machine-config-tests-ext", false, "payload binaries are always compressed"},
		{"/usr/bin/tests-extra.gz", false, "the suffix has to end the name"},
		{"/usr/lib/golang/some-tests-ext.gz", false, "outside the directories tests ship in"},
		{"/usr/bin/nested/some-tests-ext.gz", false, "not directly in /usr/bin"},
		{"../usr/bin/machine-config-tests-ext.gz", false, "escapes the image root"},
		{"", false, "no path at all"},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.want, IsCandidate(tc.file), "%s: %s", tc.file, tc.rule)
	}
}

func TestCandidatesSortsAndNormalizes(t *testing.T) {
	got := Candidates([]string{
		"./usr/bin/zz-tests-ext.gz",
		"usr/bin/oc",
		"/machine-api-tests-ext.gz",
		"etc/passwd",
	})
	assert.Equal(t, []string{"machine-api-tests-ext.gz", "usr/bin/zz-tests-ext.gz"}, got)
}
