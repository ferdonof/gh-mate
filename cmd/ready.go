package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/ghapi"
)

func newReady(d Deps) *cobra.Command {
	var number int
	var dry, asJSON bool
	c := &cobra.Command{
		Use:   "ready [--pr <number>] [--dry-run] [--json]",
		Short: "Take a draft pull request out of draft",
		Long: "Marks the draft PR ready for review. The REST API cannot do it, so gh mate uses the GraphQL mutation markPullRequestReadyForReview.\n\n" +
			"A PR that is already ready is left as it is. Without --pr it uses the open PR of the current branch.\n\n" +
			"With --json it prints one JSON document on stdout instead of the text: schema (1), pull_request (number, head, base, url), " +
			"action (marked_ready, already_ready or would_mark_ready) and ready (false after --dry-run). A failure prints nothing on stdout and exits non-zero.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			b, ok := account.FromContext(c.Context())
			rest, okRest := restFrom(c.Context())
			gql, okGQL := graphQLFrom(c.Context())
			if !ok || !okRest || !okGQL {
				return errors.New("internal error: the verified connection is missing")
			}
			client, err := ghapi.New(rest, b.Repo)
			if err != nil {
				return err
			}
			client = client.WithGraphQL(gql)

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
				return fmt.Errorf("PR #%d is not open; only an open draft can be made ready", pr.Number)
			}
			if !pr.Draft {
				if asJSON {
					return renderReadyJSON(c.OutOrStdout(), pr, readyAlready)
				}
				fmt.Fprintf(c.OutOrStdout(), "PR #%d is already ready for review\n", pr.Number)
				return nil
			}
			if pr.NodeID == "" {
				return fmt.Errorf("PR #%d has no readable id; nothing was changed", pr.Number)
			}
			if dry {
				if asJSON {
					return renderReadyJSON(c.OutOrStdout(), pr, readyWouldMark)
				}
				fmt.Fprintf(c.OutOrStdout(), "Would mark PR #%d ready for review\n%s\n", pr.Number, dryRunDone)
				return nil
			}
			if err := client.MarkReady(pr.NodeID); err != nil {
				return err
			}
			if asJSON {
				return renderReadyJSON(c.OutOrStdout(), pr, readyMarked)
			}
			fmt.Fprintf(c.OutOrStdout(), "PR #%d is ready for review: %s\n", pr.Number, Sanitize(pr.URL))
			return nil
		},
	}
	c.Flags().IntVar(&number, "pr", 0, "number of the pull request (default: the open PR of the current branch)")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document, for scripts, CI and agents")
	addDryRun(c, &dry)
	return c
}
