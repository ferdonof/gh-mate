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

func newUpdate(d Deps) *cobra.Command {
	var rebase, merge, dry, asJSON bool
	c := &cobra.Command{
		Use:   "update [--rebase|--merge] [--dry-run] [--json]",
		Short: "Bring the latest of the target branch into the current branch",
		Long: "Brings the latest origin/<target> into the current branch and pushes it: a rebase while its PR is a draft, " +
			"a merge once it is ready for review, so the reviewers' context is not rewritten. --rebase or --merge choose one. " +
			"A release is always merged, and a branch with merge commits is never rebased.\n\n" +
			"After a rebase it pushes with --force-with-lease, only to the branch's own name. It stops, changing nothing, " +
			"if origin's branch has commits this clone does not have. On a conflict it stops and says how to finish or abort.\n\n" +
			"With --json stdout holds one JSON document and the progress text goes to stderr: schema (1), dry_run, branch, target, " +
			"action (up_to_date, rebased, merged, or would_rebase and would_merge with --dry-run), unpushed (the branch has commits origin does not) and warnings. " +
			"A conflict or any other failure prints nothing on stdout: the error says how to go on.",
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
			if errors.Is(err, ghapi.ErrNoPullRequest) {
				return fmt.Errorf("%w: %q; update works on a branch with an open PR", err, branch)
			}
			if err != nil {
				return err
			}
			data, _, err := client.File(".gh-mate", pr.Base)
			if err != nil {
				return err
			}
			cfg, err := config.Parse(data)
			if err != nil {
				return err
			}
			target := model.ResolveBranch(parsed.Def.Target, cfg.Main)
			if parsed.Kind == "hotfix" {
				if _, ok := check.SupportTarget(pr.Base, cfg.Services); ok {
					target = pr.Base // the fix is for a support line: it follows that line
				}
			}
			if pr.Base != target {
				return fmt.Errorf("PR #%d goes into %q, but a %s branch goes into %s; see gh mate check", pr.Number, pr.Base, parsed.Kind, target)
			}

			if err := repo.Fetch(target); err != nil {
				return err
			}
			if err := repo.Fetch(branch); err != nil {
				return fmt.Errorf("cannot read origin's %s: %w", branch, err)
			}
			seen, err := repo.RemoteTip(branch)
			if err != nil {
				return err
			}
			head, err := repo.Tip(branch)
			if err != nil {
				return err
			}
			has, err := repo.IsAncestor(seen, head)
			if err != nil {
				return err
			}
			if !has {
				return fmt.Errorf("origin's %s has commits this clone does not have, or it was rebased here and never pushed; nothing was changed. Look with: git log %s..origin/%s", branch, branch, branch)
			}
			_, behind, err := repo.AheadBehind(branch, target)
			if err != nil {
				return err
			}
			out, errOut := c.OutOrStdout(), c.ErrOrStderr()
			doc, warned := newUpdateJSON(branch, target), &warningLog{to: errOut}
			if asJSON {
				// The document is the only thing on stdout.
				out, errOut = errOut, warned
			}
			emit := func(action string, dryRun bool) error {
				if !asJSON {
					return nil
				}
				doc.Action, doc.DryRun = action, dryRun
				doc.Warnings = append(doc.Warnings, warned.lines...)
				return renderUpdateJSON(c.OutOrStdout(), doc)
			}
			if behind == 0 {
				fmt.Fprintf(out, "%s is already up to date with origin/%s\n", branch, target)
				if head != seen {
					fmt.Fprintf(out, "It has commits that were never pushed: git push origin %s\n", branch)
					doc.Unpushed = true
				}
				return emit(updateUpToDate, false)
			}

			// A release is cut from develop: rebasing it would rewrite develop's commits.
			release := parsed.Kind == "release"
			if release && rebase {
				return errors.New("a release branch is never rebased; run gh mate update without --rebase to merge")
			}
			if rebase || (!merge && !release && pr.Draft) {
				merges, err := repo.HasMerges(branch, target)
				if err != nil {
					return err
				}
				if merges {
					return fmt.Errorf("%s has merge commits, which a rebase would drop; run: gh mate update --merge", branch)
				}
				if dry {
					fmt.Fprintf(out, "Would rebase %s on origin/%s and push it with --force-with-lease\n%s\n", branch, target, dryRunDone)
					return emit(updateWouldRebase, true)
				}
				push := fmt.Sprintf("git push --force-with-lease=%s:%s origin %s", branch, seen, branch)
				if err := repo.Rebase(target); err != nil {
					if healed, herr := healChangelog(c, d, client, repo, cfg, pr, parsed.Kind, branch, target, out); herr != nil || healed {
						if herr != nil {
							return herr
						}
						return emit(updateRebased, false)
					}
					return fmt.Errorf("the rebase on origin/%s stopped: %w\nfix the conflicts, git add them and run: git rebase --continue\nthen push with: %s\nor go back with: git rebase --abort", target, err, push)
				}
				if err := repo.PushRewritten(branch, seen); err != nil {
					return fmt.Errorf("rebased, but the push failed: %w\nonce that is solved run: %s", err, push)
				}
				fmt.Fprintf(out, "%s rebased on origin/%s and pushed\n", branch, target)
				return emit(updateRebased, false)
			}
			if dry {
				fmt.Fprintf(out, "Would merge origin/%s into %s and push it\n%s\n", target, branch, dryRunDone)
				return emit(updateWouldMerge, true)
			}
			push := "git push origin " + branch
			if err := repo.Merge(target, fmt.Sprintf("chore: merge %s into %s", target, branch)); err != nil {
				if healed, herr := healChangelog(c, d, client, repo, cfg, pr, parsed.Kind, branch, target, out); herr != nil || healed {
					if herr != nil {
						return herr
					}
					return emit(updateMerged, false)
				}
				return fmt.Errorf("the merge of origin/%s stopped: %w\nfix the conflicts, git add them and run: git commit\nthen push with: %s\nor go back with: git merge --abort", target, err, push)
			}
			if err := repo.Push(branch); err != nil {
				return fmt.Errorf("merged, but the push failed: %w\nonce that is solved run: %s", err, push)
			}
			fmt.Fprintf(out, "origin/%s merged into %s and pushed\n", target, branch)
			return emit(updateMerged, false)
		},
	}
	c.Flags().BoolVar(&rebase, "rebase", false, "rebase even if the PR is ready for review")
	c.Flags().BoolVar(&merge, "merge", false, "merge even if the PR is a draft")
	c.MarkFlagsMutuallyExclusive("rebase", "merge")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document on stdout, and the progress on stderr, for scripts, CI and agents")
	addDryRun(c, &dry)
	return c
}
