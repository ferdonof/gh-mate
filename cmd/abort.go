package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
)

func newAbort(d Deps) *cobra.Command {
	var yes, dry, asJSON bool
	c := &cobra.Command{
		Use:   "abort [--yes] [--dry-run] [--json]",
		Short: "Close the pull request and delete the current branch",
		Long: "Closes the PR of the current branch, deletes the branch on origin and in the clone, and returns to its base branch. " +
			"It asks first, because commits that were never pushed are lost; --yes answers for you.\n\n" +
			"It refuses, even with --yes, when the PR is already merged or origin's branch has commits this clone does not have.\n\n" +
			"With --json stdout holds one JSON document and the progress text, and the question, go to stderr: schema (1), dry_run, branch, base, pull_request (number, url, or null), " +
			"pr_closed, unpushed_commits, remote_branch_deleted, local_branch_deleted and warnings. Nothing is printed on stdout when it stops before changing anything. " +
			"Once the PR is closed the document is printed even if a later step fails, and then the exit code says it failed and warnings says what is left. Without a terminal --yes is still needed.",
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
			branch, parsed, err := workBranch(d.Dir)
			if err != nil {
				return err
			}
			repo := gitops.Repo{Dir: d.Dir}
			if err := repo.Clean(); err != nil {
				return err
			}

			pr, err := client.PullRequestForBranch(branch)
			open := err == nil
			if errors.Is(err, ghapi.ErrNoPullRequest) {
				merged, mergedErr := client.MergedPullRequestForBranch(branch)
				if mergedErr == nil {
					return fmt.Errorf("PR #%d of %s is already merged, so there is nothing to abort; see gh mate cleanup", merged.Number, branch)
				}
				if !errors.Is(mergedErr, ghapi.ErrNoPullRequest) {
					return mergedErr
				}
			} else if err != nil {
				return err
			}

			data, _, err := client.File(".gh-mate", model.Develop)
			if err != nil {
				return err
			}
			cfg, err := config.Parse(data)
			if err != nil {
				return err
			}
			base := model.ResolveBranch(parsed.Def.Base, cfg.Main)
			if open && parsed.Kind == "hotfix" {
				if _, ok := check.SupportTarget(pr.Base, cfg.Services); ok {
					base = pr.Base // it was cut from a support line: go back to it
				}
			}
			if err := repo.Fetch(base); err != nil {
				return err
			}
			if err := refuseIfHeldElsewhere(repo, base, "return to it"); err != nil {
				return err
			}
			head, err := repo.Tip(branch)
			if err != nil {
				return err
			}
			remote, err := repo.RemoteExists(branch)
			if err != nil {
				return err
			}
			// published: origin's branch holds nothing this clone lacks. seen is
			// where it was, and the only commit it may be deleted at.
			var seen string
			published := func() error {
				if !remote {
					return nil
				}
				if err := repo.Fetch(branch); err != nil {
					return fmt.Errorf("cannot read origin's %s: %w", branch, err)
				}
				tip, err := repo.RemoteTip(branch)
				if err != nil {
					return err
				}
				has, err := repo.IsAncestor(tip, head)
				if err != nil {
					return err
				}
				if !has {
					return fmt.Errorf("origin's %s has commits this clone does not have; look at them first (git pull), nothing was changed", branch)
				}
				seen = tip
				return nil
			}
			if err := published(); err != nil {
				return err
			}
			against := base
			if remote {
				against = branch
			}
			unpushed, err := repo.Ahead(branch, against)
			if err != nil {
				return err
			}

			out, errOut := c.OutOrStdout(), c.ErrOrStderr()
			doc, warned := newAbortJSON(branch, base), &warningLog{to: errOut}
			doc.UnpushedCommits = unpushed
			if open {
				doc.PullRequest = &abortJSONPR{Number: pr.Number, URL: pr.URL}
			}
			if asJSON {
				// The document is the only thing on stdout.
				out, errOut = errOut, warned
			}
			// Once something was changed the document is still worth printing,
			// with what is left to do.
			failed := func(err error) error {
				if asJSON && (doc.PRClosed || doc.RemoteBranchDeleted) {
					doc.Warnings = append(warned.lines, oneLine(err))
					if rerr := renderAbortJSON(c.OutOrStdout(), doc); rerr != nil {
						return rerr
					}
				}
				return err
			}
			if open {
				closing := "PR #%d will be closed: %s\n"
				if dry {
					closing = "Would close PR #%d: %s\n"
				}
				fmt.Fprintf(out, closing, pr.Number, Sanitize(pr.URL))
			}
			if unpushed > 0 {
				fmt.Fprintf(out, "%s has %d commit(s) that were never pushed; they will be lost\n", branch, unpushed)
			}
			if dry {
				if remote {
					fmt.Fprintf(out, "Would delete the remote branch %s\n", branch)
				}
				fmt.Fprintf(out, "Would switch to %s and delete the local branch %s\n", base, branch)
				fmt.Fprintln(out, dryRunDone)
				if asJSON {
					doc.DryRun = true
					return renderAbortJSON(c.OutOrStdout(), doc)
				}
				return nil
			}
			if err := confirmTo(out, d, yes, fmt.Sprintf("Delete the branch %s?", branch)); err != nil {
				return err
			}
			// The answer can take a while: look again before deleting.
			if err := published(); err != nil {
				return err
			}

			// Remote first, while still on the branch: if a step fails, the same
			// command finishes the job.
			if open {
				if err := client.ClosePullRequest(pr.Number); err != nil {
					return err
				}
				fmt.Fprintf(out, "PR #%d closed\n", pr.Number)
				doc.PRClosed = true
			}
			if remote {
				if err := repo.DeleteRemote(branch, seen); err != nil {
					return failed(fmt.Errorf("the remote branch %s was kept, because it moved or the push was refused: %w; look at it and run gh mate abort again", branch, err))
				}
				fmt.Fprintf(out, "Remote branch %s deleted\n", branch)
				doc.RemoteBranchDeleted = true
			}
			exists, err := repo.LocalExists(base)
			if err != nil {
				return failed(err)
			}
			if exists {
				err = repo.Switch(base)
			} else {
				err = repo.SwitchRemote(base)
			}
			if err != nil {
				return failed(fmt.Errorf("could not switch to %s: %w", base, err))
			}
			if err := repo.FastForward(base); err != nil {
				fmt.Fprintf(errOut, "warning: %s was not updated: %s\n", base, SanitizeError(err.Error()))
			}
			if err := repo.DeleteLocal(branch, head); err != nil {
				return failed(err)
			}
			fmt.Fprintf(out, "Local branch %s deleted; you are on %s\n", branch, base)
			if asJSON {
				doc.LocalBranchDeleted = true
				doc.Warnings = append(doc.Warnings, warned.lines...)
				return renderAbortJSON(c.OutOrStdout(), doc)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document on stdout, and the progress on stderr, for scripts, CI and agents")
	addDryRun(c, &dry)
	return c
}
