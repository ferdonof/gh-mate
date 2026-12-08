package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gh-flow/internal/account"
	"gh-flow/internal/config"
	"gh-flow/internal/ghapi"
	"gh-flow/internal/gitops"
	"gh-flow/internal/model"
)

func newAbort(d Deps) *cobra.Command {
	var yes, dry bool
	c := &cobra.Command{
		Use:   "abort [--yes] [--dry-run]",
		Short: "Close the pull request and delete the current branch",
		Long: "Closes the PR of the current branch, deletes the branch on origin and in the clone, and returns to its base branch. " +
			"It asks first, because commits that were never pushed are lost; --yes answers for you.\n\n" +
			"It refuses, even with --yes, when the PR is already merged or origin's branch has commits this clone does not have.",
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
					return fmt.Errorf("PR #%d of %s is already merged, so there is nothing to abort; see gh flow cleanup", merged.Number, branch)
				}
				if !errors.Is(mergedErr, ghapi.ErrNoPullRequest) {
					return mergedErr
				}
			} else if err != nil {
				return err
			}

			data, _, err := client.File(".gh-flow", model.Develop)
			if err != nil {
				return err
			}
			cfg, err := config.Parse(data)
			if err != nil {
				return err
			}
			base := model.ResolveBranch(parsed.Def.Base, cfg.Main)
			if err := repo.Fetch(base); err != nil {
				return err
			}
			busy, err := repo.BusyElsewhere(base)
			if err != nil {
				return err
			}
			if busy {
				return fmt.Errorf("%s is checked out in another worktree, so this clone cannot return to it; nothing was changed", base)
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

			out := c.OutOrStdout()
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
				return nil
			}
			if err := confirm(c, d, yes, fmt.Sprintf("Delete the branch %s?", branch)); err != nil {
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
			}
			if remote {
				if err := repo.DeleteRemote(branch, seen); err != nil {
					return fmt.Errorf("the remote branch %s was kept, because it moved or the push was refused: %w; look at it and run gh flow abort again", branch, err)
				}
				fmt.Fprintf(out, "Remote branch %s deleted\n", branch)
			}
			exists, err := repo.LocalExists(base)
			if err != nil {
				return err
			}
			if exists {
				err = repo.Switch(base)
			} else {
				err = repo.SwitchRemote(base)
			}
			if err != nil {
				return fmt.Errorf("could not switch to %s: %w", base, err)
			}
			if err := repo.FastForward(base); err != nil {
				fmt.Fprintf(c.ErrOrStderr(), "warning: %s was not updated: %s\n", base, SanitizeError(err.Error()))
			}
			if err := repo.DeleteLocal(branch, head); err != nil {
				return err
			}
			fmt.Fprintf(out, "Local branch %s deleted; you are on %s\n", branch, base)
			return nil
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	addDryRun(c, &dry)
	return c
}
