package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/openshift-eng/kit-ci/internal/kit"
	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/ote"
	"github.com/openshift-eng/kit-ci/internal/runner"
)

var (
	parallelGroups int
	parallelTests  int
	artifactsDir   string
	runID          string
	featureSet     string
	keepClusters   bool
)

var runCmd = &cobra.Command{
	Use:   "run <suite>...",
	Short: "Run the tests the named suites select",
	Long: `Run the tests the named suites select.

Tests run in the groups they declare — the kit.group tag or a
kit.group:<name> label — and a group is one execution, normally one
cluster: everything runs at once, capped only by the flags or by a
group that declares kit.group.serial.

The clusters a group builds are ephemeral: destroyed when the group
returns, unless --keep-clusters keeps them. A pinned --run-id
rejoins what a previous run built.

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

		sweeper := &kit.Sweeper{Keep: keepClusters}
		summary, _, err := runner.Run(ctx, catalog, found.Tests,
			ote.NewExecutor(ote.Command{}, found, ote.RunEnv{
				PullSecret: options.pullSecret,
				Release:    options.release,
				FeatureSet: featureSet,
			}), runner.Options{
				Suites:         args,
				ParallelGroups: parallelGroups,
				ParallelTests:  parallelTests,
				ArtifactDir:    artifactsDir,
				RunID:          runID,
				Sweeper:        sweeper.Sweep,
				OnResult: func(result model.Result) {
					report(cmd, result)
				},
				OnSweep: func(id string, names []string, err error) {
					if err != nil {
						cmd.Printf("WARN  sweeping the clusters of %s: %s\n", id, indent(err.Error()))
					}
					if keepClusters {
						for _, name := range names {
							cmd.Printf("KEPT  %s\n", name)
						}
					}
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
	runCmd.Flags().IntVar(&parallelGroups, "parallel-groups", 0, "groups running at once; zero is all")
	runCmd.Flags().IntVar(&parallelTests, "parallel-tests", 0, "tests of a group running at once; zero is all")
	runCmd.Flags().StringVar(&artifactsDir, "artifacts", "artifacts", "root artifact directory")
	runCmd.Flags().StringVar(&featureSet, "feature-set", "", "feature set of the clusters the tests build")
	runCmd.Flags().StringVar(&runID, "run-id", "", "fixed run id, to rejoin a previous run")
	runCmd.Flags().BoolVar(&keepClusters, "keep-clusters", false, "keep the groups' clusters instead of sweeping them")
	rootCmd.AddCommand(runCmd)
}
