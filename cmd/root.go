// Package cmd wires the gh flow subcommands.
package cmd

import (
	"io"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gh-flow/internal/account"
)

// Deps are the outside-world dependencies of the commands, injected so tests
// can replace them.
type Deps struct {
	Dir         string                            // repository directory; "" means the current one
	Identity    func(host string) (string, error) // login of the account gh would use on host
	Interactive bool                              // stdin and stdout are a terminal
	In          io.Reader
}

// DefaultDeps are the real dependencies.
func DefaultDeps() Deps {
	return Deps{
		Dir:         ".",
		Identity:    account.Active,
		Interactive: isTerminal(os.Stdin) && isTerminal(os.Stdout),
		In:          os.Stdin,
	}
}

// isTerminal reports whether f is a real terminal. A character device such as
// /dev/null is not one.
func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// skipAccount marks the commands that run without a registered account.
const skipAccount = "gh-flow/skip-account"

// NewRoot builds the root command, `gh flow`.
func NewRoot(d Deps) *cobra.Command {
	if d.Dir == "" {
		d.Dir = "."
	}
	root := &cobra.Command{
		Use:           "flow",
		Short:         "Guide developers through the Gitflow branch lifecycle",
		Long:          "gh flow guides developers through the Gitflow branch lifecycle and validates the same model in CI.\n\nEvery command except init refuses to run until the clone is registered with gh flow init, and checks on each run that the active gh account is the registered one.",
		Args:          cobra.NoArgs,
		RunE:          func(c *cobra.Command, _ []string) error { return c.Help() },
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			if runsWithoutAccount(c) {
				return nil
			}
			b, err := requireAccount(d)
			if err != nil {
				return err
			}
			c.SetContext(account.WithBinding(c.Context(), b))
			c.PrintErrf("gh flow: %s · %s · as %s\n", b.Host, b.Repo, b.Login)
			return nil
		},
	}
	root.AddCommand(newInit(d))
	return root
}

func runsWithoutAccount(c *cobra.Command) bool {
	if c.Parent() == nil {
		return true // the bare root only prints help
	}
	for p := c; p != nil; p = p.Parent() {
		if p.Annotations[skipAccount] == "true" {
			return true
		}
		switch p.Name() {
		case "help", "completion", "__complete", "__completeNoDesc":
			return true
		}
	}
	return false
}

// requireAccount verifies the clone is registered and that the origin and the
// active gh account still match the registration.
func requireAccount(d Deps) (account.Binding, error) {
	b, ok, err := account.Load(d.Dir)
	if err != nil {
		return account.Binding{}, err
	}
	if !ok {
		return account.Binding{}, account.ErrNotRegistered
	}
	remote, err := account.Origin(d.Dir)
	if err != nil {
		return account.Binding{}, err
	}
	active, err := d.Identity(b.Host)
	if err != nil {
		return account.Binding{}, err
	}
	if err := account.Check(b, remote, active); err != nil {
		return account.Binding{}, err
	}
	return b, nil
}
