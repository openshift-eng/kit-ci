package suites

import (
	"fmt"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"

	"github.com/openshift-eng/kit-ci/internal/model"
)

// The variables a qualifier may read. They are the ones the extension
// interface declares for its own qualifiers, named identically on
// purpose: an expression a component wrote for openshift-tests has to
// mean the same here, and one written here has to keep working when
// the tests it selects come from somewhere else.
func environment() (*cel.Env, error) {
	return cel.NewEnv(
		cel.Variable("name", cel.StringType),
		cel.Variable("originalName", cel.StringType),
		cel.Variable("source", cel.StringType),
		cel.Variable("labels", cel.ListType(cel.StringType)),
		cel.Variable("codeLocations", cel.ListType(cel.StringType)),
		cel.Variable("tags", cel.MapType(cel.StringType, cel.StringType)),
	)
}

// compile turns qualifiers into a predicate. A test belongs to the
// suite when any qualifier accepts it, which is how the extension
// interface reads them too.
func compile(qualifiers []string) (func(model.Test) (bool, error), error) {
	env, err := environment()
	if err != nil {
		return nil, fmt.Errorf("preparing the expression environment: %w", err)
	}

	programs := make([]cel.Program, 0, len(qualifiers))
	for _, qualifier := range qualifiers {
		ast, issues := env.Compile(qualifier)
		if issues != nil && issues.Err() != nil {
			return nil, fmt.Errorf("qualifier %q: %w", qualifier, issues.Err())
		}
		if ast.OutputType() != cel.BoolType {
			return nil, fmt.Errorf("qualifier %q answers %s, and a qualifier has to answer true or false",
				qualifier, ast.OutputType())
		}
		program, err := env.Program(ast)
		if err != nil {
			return nil, fmt.Errorf("qualifier %q: %w", qualifier, err)
		}
		programs = append(programs, program)
	}

	return func(test model.Test) (bool, error) {
		input := variables(test)
		for i, program := range programs {
			out, _, err := program.Eval(input)
			if err != nil {
				return false, fmt.Errorf("qualifier %q: %w%s", qualifiers[i], err, hint(err))
			}
			if out == types.True {
				return true, nil
			}
		}
		return false, nil
	}, nil
}

// hint explains the mistake that costs everybody their first
// qualifier. Reading a key a test does not carry is an error, not a
// false, and most tests carry no tags at all, so the obvious
// expression fails on nearly every test it is asked about.
func hint(err error) string {
	if !strings.Contains(err.Error(), "no such key") {
		return ""
	}
	return `. A test that does not declare the key is an error rather than a mismatch,` +
		` so the key has to be checked first: 'name' in tags && tags['name'] == 'value'`
}

// variables exposes a test to a qualifier. Empty collections are sent
// as empty rather than absent, so an expression reading them on a
// test that declares none gets a usable answer instead of an error.
func variables(test model.Test) map[string]any {
	labels := test.Labels
	if labels == nil {
		labels = []string{}
	}
	locations := test.CodeLocations
	if locations == nil {
		locations = []string{}
	}
	tags := test.Tags
	if tags == nil {
		tags = map[string]string{}
	}
	return map[string]any{
		"name":          test.Name,
		"originalName":  test.OriginalName,
		"source":        test.Source,
		"labels":        labels,
		"codeLocations": locations,
		"tags":          tags,
	}
}
