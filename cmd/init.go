package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
)

func newInit(d Deps) *cobra.Command {
	var login string
	var s setup
	c := &cobra.Command{
		Use:   "init [--login <account>] [--develop] [--hook] [--conventional] [--ci] [--protect]",
		Short: "Register this clone with the GitHub account it must use",
		Long: "Registers this clone with the host, the repository and the GitHub account it must use, in the clone's local git config (.git/config).\n\n" +
			"A user can be logged in to several accounts. Every other command refuses to run until the clone is registered, and checks on each run that the active gh account is the registered one.\n\n" +
			"The account is never guessed: pass --login, or confirm the active account when prompted.\n\n" +
			"Then it offers, one by one, what is not set up yet: create develop on origin from the main branch (an existing develop is never moved), " +
			"install the commit-msg hook, require Conventional Commits, add the CI check and protect the main branch and develop on GitHub " +
			"(pull request required, administrators included; the check only where the workflow already is and has passed; a rule that exists is never replaced). " +
			"Each is done only if you answer yes or pass its flag. " +
			"An existing hook or workflow is never replaced.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipAccount: "true"},
		RunE: func(c *cobra.Command, _ []string) error {
			remote, err := d.Origin(d.Dir)
			if err != nil {
				return err
			}
			conn, err := d.Connect(remote.Host)
			if err != nil {
				return err
			}
			active := conn.Login
			in := bufio.NewReader(d.In)
			switch {
			case login != "":
				if !strings.EqualFold(login, active) {
					return fmt.Errorf("--login is %s but the active gh account on %s is %s; run: gh auth switch --hostname %s --user %s",
						login, remote.Host, active, remote.Host, login)
				}
			case !d.Interactive:
				return errors.New("not running in a terminal: pass --login <account> to register this clone")
			default:
				if err := dropTypedAhead(d.In); err != nil {
					return err
				}
				fmt.Fprintf(c.OutOrStdout(), "Register %s on %s for the account %s? [y/N] ", remote.FullName(), remote.Host, active)
				answer, _ := in.ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
					return errors.New("registration aborted")
				}
			}
			b := account.Binding{Host: remote.Host, Login: active, Repo: remote.FullName()}
			if err := account.Save(d.Dir, b); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Registered %s on %s for the account %s.\n", b.Repo, b.Host, b.Login)
			client, err := ghapi.New(conn.REST, b.Repo)
			if err != nil {
				return err
			}
			if err := (installer{d: d, out: c.OutOrStdout(), in: in, repo: gitops.Repo{Dir: d.Dir}, api: client}).run(s); err != nil {
				return fmt.Errorf("the clone is registered, but the setup stopped: %w", err)
			}
			return nil
		},
	}
	c.Flags().StringVar(&login, "login", "", "GitHub account this clone must use (must be the active gh account)")
	c.Flags().BoolVar(&s.develop, "develop", false, "create develop on origin if it does not have it")
	c.Flags().BoolVar(&s.hook, "hook", false, "install the commit-msg hook in this clone")
	c.Flags().BoolVar(&s.conventional, "conventional", false, "require Conventional Commits (writes .gh-mate)")
	c.Flags().BoolVar(&s.ci, "ci", false, "add the CI check workflow")
	c.Flags().BoolVar(&s.protect, "protect", false, "protect the main branch and develop on GitHub")
	return c
}
