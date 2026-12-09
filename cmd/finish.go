package cmd

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/finish"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
)

func newFinish(d Deps) *cobra.Command {
	var number int
	var unreviewed, noChecks, dry, auto bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "finish [--pr <number>] [--unreviewed] [--no-checks] [--auto [--timeout <duration>]] [--dry-run]",
		Short: "Merge a ready pull request, delete its branch and tag a release or hotfix",
		Long: "Checks that the PR follows the Gitflow model, is not a draft, has checks and none failed or is still running, " +
			"has no conflicts, no requested change and has an approving review of its head commit by an owner, member or collaborator. If anything is missing it stops and lists it; nothing is written.\n\n" +
			"Every check that the target branch requires (branch protection or rulesets) must also be on the head commit and have passed; " +
			"if the rules cannot be read, it stops. A required check bound to an app counts only as a report of that app.\n\n" +
			"Then it merges the PR with the method of its type (squash, or a merge commit for a release), pinned to the head that was checked, " +
			"so a branch that moved after the checks is refused. The server's rules still apply. It deletes the remote branch, unless somebody pushed to it after the merge, " +
			"and for a release or hotfix it runs gh mate tag. Last, if the clone is on the branch and clean, it switches to the target " +
			"(develop after a hotfix), fast-forwards it and deletes the local branch, unless that branch has commits that were not merged or another worktree has it checked out, which it says.\n\n" +
			"Once the merge is done nothing is undone. If a later step fails, the error says which command finishes the job.\n\n" +
			"--unreviewed allows a merge with no approving review, for repositories that do not require one. It never overrides a requested change.\n\n" +
			"--auto waits, at most --timeout, while the only things in the way are checks that are running or have not shown up, " +
			"reading the PR again every 20 seconds, and merges once they have been seen passing twice. Anything else stops it at once, " +
			"and so does a new commit, a new base or a closed PR. It runs in this terminal: closing it, or Ctrl-C, merges nothing.\n\n" +
			"--no-checks allows a merge when the head commit has no check at all, for repositories without CI. " +
			"It never overrides a check that failed or is running, or a required check that is missing.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if c.Flags().Changed("timeout") && !auto {
				return errors.New("--timeout only goes with --auto")
			}
			if timeout <= 0 {
				return errors.New("--timeout must be longer than zero")
			}
			b, ok := account.FromContext(c.Context())
			rest, okRest := restFrom(c.Context())
			if !ok || !okRest {
				return errors.New("internal error: the verified connection is missing")
			}
			client, err := ghapi.New(rest, b.Repo)
			if err != nil {
				return err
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
					return fmt.Errorf("%w: %q; if it was merged already, run gh mate tag", err, branch)
				}
			}
			if err != nil {
				return err
			}
			if pr.State != "open" {
				return fmt.Errorf("PR #%d is not open (it is %s); if it was merged, run: gh mate tag --pr %d", pr.Number, map[bool]string{true: "merged", false: "closed"}[pr.Merged], pr.Number)
			}

			parsed, err := model.Parse(pr.Head)
			if err != nil {
				return fmt.Errorf("PR #%d: %w", pr.Number, err)
			}
			if parsed.Kind == model.Develop || parsed.Def.Merge == "" {
				return fmt.Errorf("gh mate finish does not merge %s PRs", parsed.Kind)
			}
			// A fork's branch is not ours to delete, and its head is not code
			// this repository's checks ran on.
			if pr.HeadRepo != b.Repo {
				return fmt.Errorf("PR #%d comes from another repository; gh mate finish only merges branches of %s", pr.Number, b.Repo)
			}
			if pr.HeadSHA == "" {
				return fmt.Errorf("PR #%d has no readable head commit; nothing was merged", pr.Number)
			}

			out, errOut := c.OutOrStdout(), c.ErrOrStderr()
			w := &waiter{out: out, sleep: d.Sleep, timeout: timeout, auto: auto && !dry}
			if w.sleep == nil {
				w.sleep = sleep
			}
			if w.now = d.Now; w.now == nil {
				w.now = time.Now
			}
			// Read on every round: the target's policy can change during a wait.
			var cfg config.Config
			pr, err = awaitReady(c.Context(), w, client, pr, func(pr ghapi.PullRequest) ([]check.Violation, finish.Input, error) {
				data, _, err := client.File(".gh-mate", pr.Base)
				if err != nil {
					return nil, finish.Input{}, err
				}
				if cfg, err = config.Parse(data); err != nil {
					return nil, finish.Input{}, err
				}
				violations, in, err := inspect(client, pr, cfg)
				in.Unreviewed, in.NoChecks = unreviewed, noChecks
				return violations, in, err
			}, auto && dry)
			if err != nil {
				return err
			}

			landing := pr.Base
			if parsed.Kind == "hotfix" {
				landing = model.Develop
			}
			tags := parsed.Kind == "release" || parsed.Kind == "hotfix"
			if dry {
				return describeFinish(out, d.Dir, pr, parsed.Def.Merge, landing, tags)
			}

			// The repository's settings choose the squash message otherwise, and
			// could drop the title that was just checked.
			title := ""
			if cfg.Convention != "" && parsed.Def.Merge == "squash" {
				title = fmt.Sprintf("%s (#%d)", pr.Title, pr.Number)
			}
			if err := client.Merge(pr.Number, parsed.Def.Merge, pr.HeadSHA, title); err != nil {
				return err
			}
			fmt.Fprintf(out, "PR #%d merged into %s (%s)\n", pr.Number, pr.Base, parsed.Def.Merge)

			// From here the merge is done and is never undone: every failure
			// is reported with the command that finishes the job.
			// Leased to the merged head: a push that came after it is kept.
			if err := (gitops.Repo{Dir: d.Dir}).DeleteRemote(pr.Head, pr.HeadSHA); err != nil {
				fmt.Fprintf(errOut, "warning: the remote branch %s was kept, because it moved after the merge or the push was refused; look at it and delete it yourself if nothing there is needed: %s\n", pr.Head, SanitizeError(err.Error()))
			} else {
				fmt.Fprintf(out, "Remote branch %s deleted\n", pr.Head)
			}

			if tags {
				merged, err := client.PullRequest(pr.Number)
				if err == nil && !merged.Merged {
					err = errors.New("the API does not report the PR as merged yet")
				}
				if err == nil {
					err = tagMerged(out, errOut, client, merged, false)
				}
				if err != nil {
					return fmt.Errorf("PR #%d is merged, but tagging failed: %w; run: gh mate tag --pr %d", pr.Number, err, pr.Number)
				}
			}

			landLocally(errOut, out, d.Dir, pr, landing)
			return nil
		},
	}
	c.Flags().IntVar(&number, "pr", 0, "number of the pull request (default: the open PR of the current branch)")
	c.Flags().BoolVar(&unreviewed, "unreviewed", false, "merge without an approving review (a requested change still stops it)")
	c.Flags().BoolVar(&noChecks, "no-checks", false, "merge a commit that has no checks (a failed, running or required check still stops it)")
	c.Flags().BoolVar(&auto, "auto", false, "wait for the checks to pass, then finish")
	c.Flags().DurationVar(&timeout, "timeout", defaultTimeout, "how long --auto waits before giving up")
	addDryRun(c, &dry)
	return c
}

// inspect reads everything the gate looks at, as it is now.
func inspect(client *ghapi.Client, pr ghapi.PullRequest, cfg config.Config) ([]check.Violation, finish.Input, error) {
	in := finish.Input{Draft: pr.Draft, Head: pr.HeadSHA}
	violations, err := check.Validate(check.Input{Head: pr.Head, Base: pr.Base, Labels: pr.Labels, Config: cfg, Tags: client.Tags,
		Title: pr.Title, Commits: func() ([]string, error) { return client.PullCommits(pr.Number) }, Listed: listed(client, pr)})
	if err != nil {
		return nil, in, err
	}
	checks, err := client.Checks(pr.HeadSHA)
	if err != nil {
		return nil, in, err
	}
	required, err := requiredChecks(client, pr.Base)
	if err != nil {
		return nil, in, err
	}
	if checks, err = attribute(client, pr.HeadSHA, required, checks); err != nil {
		return nil, in, err
	}
	reviews, err := client.Reviews(pr.Number)
	if err != nil {
		return nil, in, err
	}
	in.Checks, in.Required = gateChecks(checks), required
	for _, r := range reviews {
		in.Reviews = append(in.Reviews, finish.Review{User: r.User, State: r.State, Commit: r.Commit, Association: r.Association})
	}
	// The branch lookup does not say whether the PR conflicts. A failed
	// read only loses the explanation: GitHub refuses to merge a conflict.
	if one, err := client.PullRequest(pr.Number); err == nil && one.Conflicts {
		in.Conflicts = pr.Base
	}
	return violations, in, nil
}

func gateChecks(checks []ghapi.Check) []finish.Check {
	var out []finish.Check
	for _, ch := range checks {
		out = append(out, finish.Check{Name: ch.Name, Done: ch.Done, Conclusion: ch.Conclusion, App: ch.App, Status: ch.Status})
	}
	return out
}

// attribute names the App behind the statuses the requirements need it for.
func attribute(client *ghapi.Client, sha string, required []finish.Required, checks []ghapi.Check) ([]ghapi.Check, error) {
	var wanted []ghapi.Required
	for _, r := range required {
		wanted = append(wanted, ghapi.Required{Context: r.Name, App: r.App})
	}
	return client.AttributeStatuses(sha, wanted, checks)
}

func requiredChecks(client *ghapi.Client, branch string) ([]finish.Required, error) {
	required, err := client.RequiredChecks(branch)
	if err != nil {
		return nil, err
	}
	var out []finish.Required
	for _, r := range required {
		out = append(out, finish.Required{Name: r.Context, App: r.App})
	}
	return out, nil
}

// landLocally switches the clone to the branch the work landed on, fast-forwards
// it and deletes the merged local branch. The merge is already done, so nothing
// here fails the command: each problem is a warning that says what is left.
func landLocally(warn, out io.Writer, dir string, pr ghapi.PullRequest, landing string) {
	r := gitops.Repo{Dir: dir}
	cur, err := currentBranch(dir)
	if err != nil || cur != pr.Head {
		// Not on the branch: there is nothing to leave. A stale local copy
		// is still removed, if it has nothing unmerged.
		deleteLocal(warn, out, r, pr)
		return
	}
	if err := r.Clean(); err != nil {
		fmt.Fprintf(warn, "warning: the clone has uncommitted changes, so it was left on %s; switch to %s and update it yourself\n", pr.Head, landing)
		return
	}
	if err := r.Fetch(landing); err != nil {
		fmt.Fprintf(warn, "warning: could not fetch %s: %s\n", landing, SanitizeError(err.Error()))
		return
	}
	if held, herr := heldNote(r, landing); herr == nil && held != "" {
		fmt.Fprintf(warn, "warning: the clone was left on %s because %s is %s; switch to %s and update it there\n", pr.Head, landing, held, landing)
		return
	}
	exists, err := r.LocalExists(landing)
	if err == nil {
		if exists {
			err = r.Switch(landing)
		} else {
			err = r.SwitchRemote(landing)
		}
	}
	if err == nil {
		err = r.FastForward(landing)
	}
	if err != nil {
		fmt.Fprintf(warn, "warning: could not bring the clone to %s: %s\n", landing, SanitizeError(err.Error()))
		return
	}
	fmt.Fprintf(out, "Clone is on %s, up to date\n", landing)
	deleteLocal(warn, out, r, pr)
}

func deleteLocal(warn, out io.Writer, r gitops.Repo, pr ghapi.PullRequest) {
	if held, err := heldNote(r, pr.Head); err == nil && held != "" {
		fmt.Fprintf(warn, "warning: local branch %s was kept: it is %s\n", pr.Head, held)
		return
	}
	if err := r.DeleteLocal(pr.Head, pr.HeadSHA); err != nil {
		fmt.Fprintf(warn, "warning: %s\n", SanitizeError(err.Error()))
		return
	}
	fmt.Fprintf(out, "Local branch %s deleted\n", pr.Head)
}
