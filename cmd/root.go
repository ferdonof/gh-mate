// Package cmd wires the gh flow subcommands.
package cmd

import "github.com/spf13/cobra"

// NewRoot builds the root command, `gh flow`.
func NewRoot() *cobra.Command {
	return &cobra.Command{
		Use:           "flow",
		Short:         "Guide developers through the Gitflow branch lifecycle",
		Long:          "gh flow guides developers through the Gitflow branch lifecycle and validates the same model in CI.",
		Args:          cobra.NoArgs,
		RunE:          func(c *cobra.Command, _ []string) error { return c.Help() },
		SilenceUsage:  true,
		SilenceErrors: true,
	}
}
