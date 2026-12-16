package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/openshift-eng/kit-ci/internal/config"
	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/ote"
	"github.com/openshift-eng/kit-ci/internal/suites"
)

var (
	listOutput string
	listSuite  string
)

// discover resolves the sources of the configuration and asks their
// binaries what they advertise.
func discover(ctx context.Context, cfg *config.Config) (*ote.Discovered, *suites.Catalog, error) {
	resolver, cleanup, err := newResolver()
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()

	binaries, err := resolver.Resolve(ctx, cfg.Release, cfg.Sources)
	if err != nil {
		return nil, nil, err
	}
	found, err := ote.Discover(ctx, ote.Command{}, binaries)
	if err != nil {
		return nil, nil, err
	}

	var declarations []suites.Declaration
	for _, extension := range found.Extensions {
		declarations = append(declarations, extension.Declaration())
	}
	catalog, err := suites.NewCatalog(declarations)
	if err != nil {
		return nil, nil, err
	}
	return found, catalog, nil
}

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List the tests the configured sources advertise",
	Long: `List the tests the configured sources advertise.

Every test binary is asked to identify itself before it is asked for
its tests, so a file that was picked up by name but is not a test
extension is reported here rather than at run time.

With --suite, only the tests that suite selects are listed.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadRunConfig()
		if err != nil {
			return err
		}
		found, catalog, err := discover(cmd.Context(), cfg)
		if err != nil {
			return err
		}

		tests := found.Tests
		if listSuite != "" {
			if tests, err = catalog.Select(listSuite, tests); err != nil {
				return err
			}
		}
		return writeTests(cmd, tests)
	},
}

func writeTests(cmd *cobra.Command, tests []model.Test) error {
	switch listOutput {
	case "names":
		for _, test := range tests {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), test.Name)
		}
		return nil
	case "json":
		return encode(cmd, tests)
	case "wide":
		out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(out, "SOURCE\tNAME")
		for _, test := range tests {
			_, _ = fmt.Fprintf(out, "%s\t%s\n", test.Source, test.Name)
		}
		return out.Flush()
	default:
		return fmt.Errorf("unknown output %q, expected names, wide or json", listOutput)
	}
}

var listSuitesCmd = &cobra.Command{
	Use:   "suites",
	Short: "List the suites a run can choose from",
	Long: `List the suites a run can choose from.

The catalogue holds the suites the test binaries declare. A suite that
only exists because another names it as a parent is listed too: that
is how a component joins an aggregate without anybody declaring the
aggregate first.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadRunConfig()
		if err != nil {
			return err
		}
		_, catalog, err := discover(cmd.Context(), cfg)
		if err != nil {
			return err
		}
		listed := catalog.Suites()

		switch listOutput {
		case "names":
			for _, suite := range listed {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), suite.Name)
			}
			return nil
		case "json":
			return encode(cmd, listed)
		case "wide":
			out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(out, "NAME\tPARALLELISM\tTIMEOUT")
			for _, suite := range listed {
				_, _ = fmt.Fprintf(out, "%s\t%s\t%s\n",
					suite.Name, count(suite.Parallelism), duration(suite.TestTimeout))
			}
			return out.Flush()
		default:
			return fmt.Errorf("unknown output %q, expected names, wide or json", listOutput)
		}
	},
}

func count(n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprint(n)
}

func duration(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	return d.String()
}

func encode(cmd *cobra.Command, value any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func init() {
	bindSourceFlags(listCmd)
	listCmd.PersistentFlags().StringVarP(&listOutput, "output", "o", "names",
		"output format: names, wide or json")
	listCmd.Flags().StringVar(&listSuite, "suite", "", "list only the tests this suite selects")
	listCmd.AddCommand(listSuitesCmd)
	rootCmd.AddCommand(listCmd)
}
