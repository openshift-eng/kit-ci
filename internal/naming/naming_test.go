package naming

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSanitize(t *testing.T) {
	for _, test := range []struct{ name, want string }{
		{name: "openshift/machine-config-operator/integration",
			want: "openshift-machine-config-operator-integration"},
		{name: "openshift:payload:fake", want: "openshift-payload-fake"},
		{name: "A Suite NAME", want: "a-suite-name"},
		{name: "--leading and trailing--", want: "leading-and-trailing"},
		{name: "cañón", want: "ca--n"},
		{name: "///", want: ""},
		{name: "", want: ""},
	} {
		assert.Equal(t, test.want, Sanitize(test.name), test.name)
	}
}
