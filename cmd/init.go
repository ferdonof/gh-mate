package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gh-flow/internal/account"
)

func newInit(d Deps) *cobra.Command {
	var login string
	c := &cobra.Command{
		Use:   "init",
		Short: "Register this clone with the GitHub account it must use",
		Long: "Registers this clone with the host, the repository and the GitHub account it must use, in the clone's local git config (.git/config).\n\n" +
			"A user can be logged in to several accounts. Every other command refuses to run until the clone is registered, and checks on each run that the active gh account is the registered one.\n\n" +
			"The account is never guessed: pass --login, or confirm the active account when prompted.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{skipAccount: "true"},
		RunE: func(c *cobra.Command, _ []string) error {
			remote, err := account.Origin(d.Dir)
			if err != nil {
				return err
			}
			conn, err := d.Connect(remote.Host)
			if err != nil {
				return err
			}
			active := conn.Login
			switch {
			case login != "":
				if !strings.EqualFold(login, active) {
					return fmt.Errorf("--login is %s but the active gh account on %s is %s; run: gh auth switch --hostname %s --user %s",
						login, remote.Host, active, remote.Host, login)
				}
			case !d.Interactive:
				return errors.New("not running in a terminal: pass --login <account> to register this clone")
			default:
				fmt.Fprintf(c.OutOrStdout(), "Register %s on %s for the account %s? [y/N] ", remote.FullName(), remote.Host, active)
				answer, _ := bufio.NewReader(d.In).ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
					return errors.New("registration aborted")
				}
			}
			b := account.Binding{Host: remote.Host, Login: active, Repo: remote.FullName()}
			if err := account.Save(d.Dir, b); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Registered %s on %s for the account %s.\n", b.Repo, b.Host, b.Login)
			return nil
		},
	}
	c.Flags().StringVar(&login, "login", "", "GitHub account this clone must use (must be the active gh account)")
	return c
}
