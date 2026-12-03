package suites

import (
	"fmt"
	"sort"

	"github.com/openshift-eng/kit-ci/internal/model"
)

// Declaration is a set of suites and the one who declared them.
type Declaration struct {
	// By names the declarer. It appears in the errors the catalogue
	// raises about the names it was given, and nowhere else: it is
	// not part of what a suite is, only of how it arrived.
	By     string
	Suites []Suite
}

// Catalog is every suite a run can choose from.
type Catalog struct {
	byName map[string]*Suite
}

// NewCatalog gathers declarations into one catalogue and folds each
// suite into the parents it declares, so asking for a parent asks for
// everything its children select.
//
// A name may only be declared once: a suite is the contract between
// whoever writes tests and whoever runs them, and two sources
// claiming the same name means one of them is being ignored.
func NewCatalog(declarations []Declaration) (*Catalog, error) {
	catalog := &Catalog{byName: make(map[string]*Suite)}
	// Who declared what, kept only long enough to name both sides of
	// a name claimed twice.
	declaredBy := make(map[string]string)

	for _, declaration := range declarations {
		if declaration.By == "" {
			return nil, fmt.Errorf("a declaration of %d suites names no declarer", len(declaration.Suites))
		}
		for _, suite := range declaration.Suites {
			if suite.Name == "" {
				return nil, fmt.Errorf("%s declares a suite with no name", declaration.By)
			}
			if _, repeated := catalog.byName[suite.Name]; repeated {
				return nil, fmt.Errorf("the suite %q is declared by %s and by %s, and a suite can only have one source",
					suite.Name, declaredBy[suite.Name], declaration.By)
			}
			copied := suite
			catalog.byName[suite.Name] = &copied
			declaredBy[suite.Name] = declaration.By
		}
	}

	catalog.adoptOrphanParents()
	catalog.mergeIntoParents()
	return catalog, nil
}

// adoptOrphanParents creates the aggregates nobody declared. A
// component attaches its suite to a parent from its own code; that
// parent is a kit-ci concept and no extension has to know about it,
// so the catalogue brings it into being when it is first referenced.
func (c *Catalog) adoptOrphanParents() {
	for _, suite := range c.suites() {
		for _, parent := range suite.Parents {
			if _, declared := c.byName[parent]; declared {
				continue
			}
			c.byName[parent] = &Suite{Name: parent}
		}
	}
}

// mergeIntoParents copies every suite's qualifiers into its parents,
// repeating until nothing moves so that a chain of any depth settles.
func (c *Catalog) mergeIntoParents() {
	for {
		moved := false
		for _, child := range c.suites() {
			for _, name := range child.Parents {
				parent, ok := c.byName[name]
				if !ok || parent == child {
					continue
				}
				for _, qualifier := range child.Qualifiers {
					if parent.adopt(qualifier) {
						moved = true
					}
				}
			}
		}
		if !moved {
			return
		}
	}
}

// adopt adds a qualifier the suite does not have yet.
func (s *Suite) adopt(qualifier string) bool {
	for _, existing := range s.Qualifiers {
		if existing == qualifier {
			return false
		}
	}
	s.Qualifiers = append(s.Qualifiers, qualifier)
	return true
}

// Suites returns the catalogue in name order.
func (c *Catalog) Suites() []Suite {
	suites := make([]Suite, 0, len(c.byName))
	for _, suite := range c.suites() {
		suites = append(suites, *suite)
	}
	sort.Slice(suites, func(i, j int) bool { return suites[i].Name < suites[j].Name })
	return suites
}

// suites returns the catalogue's entries in name order, so that
// building it is deterministic.
func (c *Catalog) suites() []*Suite {
	names := make([]string, 0, len(c.byName))
	for name := range c.byName {
		names = append(names, name)
	}
	sort.Strings(names)

	suites := make([]*Suite, 0, len(names))
	for _, name := range names {
		suites = append(suites, c.byName[name])
	}
	return suites
}

// Suite returns one suite by name.
func (c *Catalog) Suite(name string) (Suite, error) {
	suite, ok := c.byName[name]
	if !ok {
		return Suite{}, fmt.Errorf("no suite named %q (run 'kit-ci list suites' to see the %d there are)",
			name, len(c.byName))
	}
	return *suite, nil
}

// Select returns the tests of a suite, in the order they were given.
//
// A suite with no qualifiers selects nothing. The extension interface
// reads an empty set as "everything", which is safe there because a
// suite is always asked of the one binary that declared it; here a
// suite reaches every provider in the run, and an aggregate that
// nobody contributed to would quietly become "run it all".
func (c *Catalog) Select(name string, tests []model.Test) ([]model.Test, error) {
	suite, err := c.Suite(name)
	if err != nil {
		return nil, err
	}
	if len(suite.Qualifiers) == 0 {
		return nil, fmt.Errorf("the suite %q selects nothing: it has no qualifiers of its own and no suite names it as a parent",
			name)
	}

	matches, err := compile(suite.Qualifiers)
	if err != nil {
		return nil, fmt.Errorf("the suite %q: %w", name, err)
	}

	selected := make([]model.Test, 0, len(tests))
	for _, test := range tests {
		ok, err := matches(test)
		if err != nil {
			return nil, fmt.Errorf("the suite %q, on the test %q: %w", name, test.Name, err)
		}
		if ok {
			selected = append(selected, test)
		}
	}
	return selected, nil
}
