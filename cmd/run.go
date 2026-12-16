package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/openshift-eng/kit-ci/internal/config"
	"github.com/openshift-eng/kit-ci/internal/junit"
	"github.com/openshift-eng/kit-ci/internal/kit"
	"github.com/openshift-eng/kit-ci/internal/model"
	"github.com/openshift-eng/kit-ci/internal/ote"
	"github.com/openshift-eng/kit-ci/internal/runner"
	"github.com/openshift-eng/kit-ci/pkg/version"
)

var (
	parallelGroups int
	parallelTests  int
	artifactsDir   string
	junitDir       string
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

		cfg, err := loadRunConfig()
		if err != nil {
			return err
		}
		found, catalog, err := discover(cmd.Context(), cfg)
		if err != nil {
			return err
		}

		sweeper := &kit.Sweeper{Keep: keepClusters}
		started := time.Now()
		summary, results, err := runner.Run(ctx, catalog, found.Tests,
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
		// Report even an interrupted run.
		writeJunitReport(cmd, cfg, found, results, started)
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

// writeJunitReport writes the jUnit report of the run, every test in
// one suite. A report that cannot be written is a warning: it does
// not change the outcome of the run.
func writeJunitReport(cmd *cobra.Command, cfg *config.Config, found *ote.Discovered, results []model.Result, started time.Time) {
	dir := junitDir
	if dir == "" {
		dir = filepath.Join(artifactsDir, "junit")
	}
	sources := make(map[string]junit.Source, len(found.Extensions))
	for _, extension := range found.Extensions {
		sources[extension.Component.String()] = junit.Source{
			Image:  extension.Source,
			Binary: filepath.Base(extension.Binary),
			URL:    extension.SourceURL,
			Commit: extension.Commit,
		}
	}
	path, err := junit.Write(dir, junit.Build(cfg.JUnitTestSuite, junit.Meta{
		Version:    version.Raw,
		Release:    cfg.Release,
		FeatureSet: featureSet,
		Duration:   time.Since(started),
		Sources:    sources,
	}, results), started)
	if err != nil {
		cmd.Printf("WARN  writing the jUnit XML report: %s\n", indent(err.Error()))
		return
	}
	cmd.Printf("jUnit XML report placed at %s\n", path)
}

func indent(text string) string {
	return strings.ReplaceAll(text, "\n", "\n      ")
}

func init() {
	bindSourceFlags(runCmd)
	runCmd.Flags().IntVar(&parallelGroups, "parallel-groups", 0, "groups running at once; zero is all")
	runCmd.Flags().IntVar(&parallelTests, "parallel-tests", 0, "tests of a group running at once; zero is all")
	runCmd.Flags().StringVar(&artifactsDir, "artifacts", "artifacts", "root artifact directory")
	runCmd.Flags().StringVar(&junitDir, "junit-dir", "",
		"directory for the jUnit XML reports (default <artifacts>/junit)")
	runCmd.Flags().StringVar(&options.junitTestSuite, "junit-testsuite", "",
		"name of the jUnit test suite in the reports (default "+config.DefaultJUnitTestSuite+")")
	runCmd.Flags().StringVar(&featureSet, "feature-set", "", "feature set of the clusters the tests build")
	runCmd.Flags().StringVar(&runID, "run-id", "", "fixed run id, to rejoin a previous run")
	runCmd.Flags().BoolVar(&keepClusters, "keep-clusters", false, "keep the groups' clusters instead of sweeping them")
	rootCmd.AddCommand(runCmd)
}
