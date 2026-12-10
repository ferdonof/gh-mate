package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
)

type finished struct {
	branch, tip, state string
	number             int
}

func newCleanup(d Deps) *cobra.Command {
	var yes, dry, asJSON bool
	c := &cobra.Command{
		Use:   "cleanup [--yes] [--dry-run] [--json]",
		Short: "Delete local branches whose pull request is merged or closed",
		Long: "Lists the local branches whose PR is merged or closed and asks before deleting them; --yes answers for you.\n\n" +
			"A branch is only deleted when every one of its commits is in that PR: work that was never pushed is kept. " +
			"The current branch, shared branches and branches outside the model are never touched, and so is a branch that another worktree has checked out; nothing on origin is changed.\n\n" +
			"With --json stdout holds one JSON document and the progress text, and the question, go to stderr: schema (1), dry_run, " +
			"branches (branch, pull_request, state, deleted), kept (branch, reason) and warnings. Nothing is printed on stdout when it stops before deleting anything; " +
			"once it deletes, the document is printed even if a delete fails, and then the exit code says so. Without a terminal --yes is still needed.",
		Args: cobra.NoArgs,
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
			repo := gitops.Repo{Dir: d.Dir}
			branches, err := repo.LocalBranches()
			if err != nil {
				return err
			}
			current, err := currentBranch(d.Dir)
			if err != nil {
				return err
			}

			out, errOut := c.OutOrStdout(), c.ErrOrStderr()
			warned := &warningLog{to: errOut}
			if asJSON {
				// The document is the only thing on stdout.
				out, errOut = errOut, warned
			}
			doc := newCleanupJSON(dry)
			var done []finished
			keep := func(branch, reason string) {
				doc.Kept = append(doc.Kept, cleanupJSONKept{Branch: branch, Reason: reason})
			}
			emit := func() error {
				if !asJSON {
					return nil
				}
				doc.Warnings = warned.lines
				return renderCleanupJSON(c.OutOrStdout(), doc)
			}
			for _, branch := range branches {
				parsed, err := model.Parse(branch)
				if err != nil || parsed.Kind == model.Develop || branch == current {
					continue
				}
				prs, err := client.PullRequestsForBranch(branch)
				if err != nil {
					return err // nothing was deleted yet
				}
				tip, err := repo.Tip(branch)
				if err != nil {
					return err
				}
				open, state, number := false, "", 0
				for _, pr := range prs {
					if pr.State == "open" {
						open = true
						continue
					}
					if pr.HeadSHA == "" {
						continue
					}
					in := pr.HeadSHA == tip
					if !in {
						// A head the clone does not have cannot prove anything.
						in, err = repo.IsAncestor(tip, pr.HeadSHA)
						in = in && err == nil
					}
					if in {
						state, number = "closed", pr.Number
						if pr.Merged {
							state = "merged"
						}
					}
				}
				switch {
				case open || len(prs) == 0:
				case state == "":
					keep(branch, "it has commits that are not in its finished PR")
				default:
					held, err := heldNote(repo, branch)
					if err != nil {
						return err
					}
					if held != "" {
						keep(branch, held)
						continue
					}
					done = append(done, finished{branch, tip, state, number})
				}
			}

			for _, k := range doc.Kept {
				fmt.Fprintf(out, "Kept %s: %s\n", k.Branch, k.Reason)
			}
			if len(done) == 0 {
				fmt.Fprintln(out, "Nothing to clean up")
				return emit()
			}
			fmt.Fprintln(out, "Local branches to delete:")
			for _, f := range done {
				fmt.Fprintf(out, "  %s (PR #%d %s)\n", f.branch, f.number, f.state)
				doc.Branches = append(doc.Branches, cleanupJSONBranch{Branch: f.branch, PullRequest: f.number, State: f.state})
			}
			if dry {
				fmt.Fprintln(out, dryRunDone)
				return emit()
			}
			if err := confirmTo(out, d, yes, fmt.Sprintf("Delete these %d branch(es)?", len(done))); err != nil {
				return err
			}
			failed := 0
			for i, f := range done {
				// Only if it still is where it was when it was listed.
				if err := repo.DeleteLocal(f.branch, f.tip); err != nil {
					fmt.Fprintf(errOut, "warning: %s\n", SanitizeError(err.Error()))
					failed++
					continue
				}
				fmt.Fprintf(out, "Deleted %s\n", f.branch)
				doc.Branches[i].Deleted = true
			}
			if err := emit(); err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf("%d branch(es) could not be deleted", failed)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document on stdout, and the progress on stderr, for scripts, CI and agents")
	addDryRun(c, &dry)
	return c
}
