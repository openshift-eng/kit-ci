package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/ote"
	"github.com/openshift-eng/kit-ci/internal/runner"
)

var (
	parallelGroups int
	parallelTests  int
	artifactsDir   string
)

var runCmd = &cobra.Command{
	Use:   "run <suite>...",
	Short: "Run the tests the named suites select",
	Long: `Run the tests the named suites select.

Each group of tests a suite selects — declared with the kit.group tag
or a kit.group:<name> label — is one execution: one run-test
invocation per extension, with the suite's concurrency and timeout.
The tests of a group share what their setup builds, normally one
cluster. kit.group.serial runs the group one test at a time, whatever
the suite's concurrency.

A test that never answered is reported as failed rather than
missing; non-fatal failures do not fail the run.`,
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer cancel()

		found, catalog, err := discover(cmd.Context())
		if err != nil {
			return err
		}

		summary, _, err := runner.Run(ctx, catalog, found.Tests,
			ote.NewExecutor(ote.Command{}, found), runner.Options{
				Suites:         args,
				ParallelGroups: parallelGroups,
				ParallelTests:  parallelTests,
				ArtifactDir:    artifactsDir,
				OnResult: func(result model.Result) {
					report(cmd, result)
				},
			})
		if err != nil {
			return err
		}

		cmd.Printf("summary: %d suites, %d groups, %d tests: %d passed, %d failed, %d skipped\n",
			summary.Suites, summary.Groups, summary.Tests, summary.Passed, summary.Failed, summary.Skipped)
		if summary.Blocking {
			return fmt.Errorf("blocking test failures")
		}
		return nil
	},
}

// report prints one result as it arrives.
func report(cmd *cobra.Command, result model.Result) {
	switch result.Status {
	case model.StatusPassed:
		cmd.Printf("PASS  %s\n", result.Name)
	case model.StatusSkipped:
		cmd.Printf("SKIP  %s\n", result.Name)
	default:
		cmd.Printf("FAIL  %s\n", result.Name)
		if result.Error != "" {
			cmd.Printf("      %s\n", indent(result.Error))
		}
	}
}

func indent(text string) string {
	return strings.ReplaceAll(text, "\n", "\n      ")
}

func init() {
	bindSourceFlags(runCmd)
	runCmd.Flags().IntVar(&parallelGroups, "parallel-groups", 1,
		"how many groups run at once, which bounds how many clusters exist at once")
	runCmd.Flags().IntVar(&parallelTests, "parallel-tests", 1,
		"concurrency of a group the suite declares none for")
	runCmd.Flags().StringVar(&artifactsDir, "artifacts", "artifacts", "root artifact directory")
	rootCmd.AddCommand(runCmd)
}
