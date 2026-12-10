package cmd

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// newCommands prints what each action takes. It reads the command tree, never a
// copy of it, so it cannot disagree with --help.
func newCommands(d Deps) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "commands [action] [--json]",
		Short: "List the actions and the parameters each one takes",
		Long: "Lists every action of gh mate with its usage, what it is for and each of its flags, with the type of the value and the default. Give the name of an action to see only that one; gh mate <action> --help adds the long explanation.\n\n" +
			"With --json it prints one JSON document: schema (1) and actions, each with name, usage, description and flags (name, type, default and description).",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{skipAccount: "true"},
		RunE: func(c *cobra.Command, args []string) error {
			root := c.Root()
			var shown []*cobra.Command
			for _, sub := range root.Commands() {
				if sub.Hidden || !sub.IsAvailableCommand() || sub.Name() == c.Name() || sub.Name() == "help" || sub.Name() == "completion" {
					continue
				}
				if len(args) == 1 && sub.Name() != args[0] {
					continue
				}
				shown = append(shown, sub)
			}
			if len(args) == 1 && len(shown) == 0 {
				return fmt.Errorf("no action called %q; run gh mate commands to see them all", args[0])
			}
			sort.Slice(shown, func(i, j int) bool { return shown[i].Name() < shown[j].Name() })
			if asJSON {
				return renderCommandsJSON(c.OutOrStdout(), shown)
			}
			for i, sub := range shown {
				if i > 0 {
					fmt.Fprintln(c.OutOrStdout())
				}
				describeAction(c.OutOrStdout(), sub)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the reference as one JSON document, for scripts, CI and agents")
	return c
}

func describeAction(out io.Writer, c *cobra.Command) {
	fmt.Fprintf(out, "gh mate %s\n  %s\n", c.Use, c.Short)
	var lines [][2]string
	eachFlag(c, func(f *pflag.Flag) {
		name := "--" + f.Name
		if f.Shorthand != "" {
			name = "-" + f.Shorthand + ", " + name
		}
		if t := f.Value.Type(); t != "bool" {
			name += " <" + t + ">"
		}
		desc := f.Usage
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" && f.DefValue != "[]" {
			desc += fmt.Sprintf(" (default %s)", f.DefValue)
		}
		lines = append(lines, [2]string{name, desc})
	})
	if len(lines) == 0 {
		fmt.Fprintln(out, "  no flags")
		return
	}
	width := 0
	for _, l := range lines {
		width = max(width, len(l[0]))
	}
	for _, l := range lines {
		fmt.Fprintf(out, "    %-*s  %s\n", width, l[0], strings.TrimSpace(l[1]))
	}
}
