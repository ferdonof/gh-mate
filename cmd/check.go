package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/ghapi"
)

func newCheck(d Deps) *cobra.Command {
	var number int
	c := &cobra.Command{
		Use:   "check [--pr <number>]",
		Short: "Validate a pull request against the Gitflow model",
		Long: "Validates a pull request against the fixed Gitflow model: the branch type, the target branch, the release-type label " +
			"and, on a release/*, that the version in the name is still the next one after the latest tag. " +
			"When .gh-mate lists several services, a hotfix/* PR also needs exactly one service/<name> label naming one of them. " +
			"When .gh-mate declares commits.convention, it also validates the title and the commits of a squashed PR.\n\n" +
			"The parameters in .gh-mate are read from the PR's TARGET branch, never from its head, so a PR cannot change the rules it is validated with.\n\n" +
			"Inside GitHub Actions it needs no registered clone: it takes the repository from the runner, the token from GH_TOKEN or GITHUB_TOKEN, and --pr is required.\n\n" +
			"Without --pr it validates the open PR of the current branch. It exits with an error and explains every rule that fails.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{ciCheck: "true"},
		RunE: func(c *cobra.Command, _ []string) error {
			b, ok := account.FromContext(c.Context())
			rest, okRest := restFrom(c.Context())
			if !ok || !okRest {
				return errors.New("internal error: the verified connection is missing")
			}
			client, err := ghapi.New(rest, b.Repo)
			if err != nil {
				return err
			}

			if inActions(d) && !c.Flags().Changed("pr") {
				return errors.New("inside GitHub Actions pass --pr <number>: there is no branch to look it up from")
			}

			var pr ghapi.PullRequest
			if c.Flags().Changed("pr") {
				pr, err = client.PullRequest(number)
			} else {
				var branch string
				if branch, err = currentBranch(d.Dir); err != nil {
					return err
				}
				pr, err = client.PullRequestForBranch(branch)
				if errors.Is(err, ghapi.ErrNoPullRequest) {
					return fmt.Errorf("%w: %q; open one with gh mate start, or pass --pr <number>", err, branch)
				}
			}
			if err != nil {
				return err
			}

			if pr.State != "open" {
				return fmt.Errorf("PR #%d is not open (it is %s); check only validates open pull requests", pr.Number, map[bool]string{true: "merged", false: "closed"}[pr.Merged])
			}

			// The rules come from the target branch, never from the PR's own branch.
			data, _, err := client.File(".gh-mate", pr.Base)
			if err != nil {
				return err
			}
			cfg, err := config.Parse(data)
			if err != nil {
				return err
			}

			violations, err := check.Validate(check.Input{Head: pr.Head, Base: pr.Base, Labels: pr.Labels, Config: cfg, Tags: client.Tags,
				Title: pr.Title, Commits: func() ([]string, error) { return client.PullCommits(pr.Number) }})
			if err != nil {
				return err
			}
			out := c.OutOrStdout()
			if len(violations) == 0 {
				fmt.Fprintf(out, "PR #%d %s -> %s follows the Gitflow model\n", pr.Number, pr.Head, pr.Base)
				return nil
			}
			fmt.Fprintf(out, "PR #%d does not follow the Gitflow model:\n", pr.Number)
			for _, v := range violations {
				fmt.Fprintf(out, "  [%s] %s\n", v.Rule, v.Message)
			}
			return fmt.Errorf("%d rule(s) failed", len(violations))
		},
	}
	c.Flags().IntVar(&number, "pr", 0, "number of the pull request to validate (default: the open PR of the current branch)")
	return c
}
