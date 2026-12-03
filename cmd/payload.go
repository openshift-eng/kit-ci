package cmd

import (
	"fmt"
	"sort"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var payloadCmd = &cobra.Command{
	Use:   "payload",
	Short: "Inspect the test binaries a release payload carries",
}

var payloadReferencesCmd = &cobra.Command{
	Use:   "references",
	Short: "List the component images of a release payload",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		if cfg.Release == "" {
			return fmt.Errorf("no release payload: set release in the configuration or pass --release")
		}

		resolver, cleanup, err := newResolver()
		if err != nil {
			return err
		}
		defer cleanup()

		references, err := resolver.References(cmd.Context(), cfg.Release)
		if err != nil {
			return err
		}

		components := make([]string, 0, len(references))
		for component := range references {
			components = append(components, component)
		}
		sort.Strings(components)

		out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		for _, component := range components {
			_, _ = fmt.Fprintf(out, "%s\t%s\n", component, references[component])
		}
		return out.Flush()
	},
}

var payloadExtractCmd = &cobra.Command{
	Use:   "extract",
	Short: "Extract the test binaries of the configured sources",
	Long: `Extract the test binaries of the configured sources.

Binaries are decompressed, made executable and kept in the cache, keyed
by the digest of the image they came from, so later runs reuse them.
The local paths are printed to standard output, one per line.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadRunConfig()
		if err != nil {
			return err
		}
		resolver, cleanup, err := newResolver()
		if err != nil {
			return err
		}
		defer cleanup()

		binaries, err := resolver.Resolve(cmd.Context(), cfg.Release, cfg.Sources)
		if err != nil {
			return err
		}
		for _, binary := range binaries {
			cmd.PrintErrf("%s: %s\n", binary.Source, binary.Path)
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), binary.Path)
		}
		return nil
	},
}

func init() {
	bindSourceFlags(payloadCmd)
	payloadCmd.AddCommand(payloadReferencesCmd, payloadExtractCmd)
	rootCmd.AddCommand(payloadCmd)
}
