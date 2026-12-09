package cmd

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/bump"
	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/finish"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
)

func newFinish(d Deps) *cobra.Command {
	var number int
	var unreviewed, noChecks, dry, auto, asJSON bool
	var major, minor, patch, noBump bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "finish [--pr <number>] [--unreviewed] [--no-checks] [--auto [--timeout <duration>]] [--major|--minor|--patch|--no-bump] [--dry-run] [--json]",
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
			"It never overrides a check that failed or is running, or a required check that is missing.\n\n" +
			"--major, --minor, --patch and --no-bump say how much the merge moves the version of the next release (gh mate start release ... auto takes the highest of the PRs it contains). " +
			"At most one, and only for a feature, bugfix or chore PR. Without one, a feature counts as minor, a bugfix as patch and a chore as nothing, and nothing is written: " +
			"with one, the PR gets the label bump/<level> before it is merged, and nothing is merged if the label cannot be written. A flag that contradicts a bump/* label the PR already has is refused: remove that label first.\n\n" +
			"With --json stdout holds one JSON document and the progress text goes to stderr: schema (1), pull_request (number, head, base, url), merged, dry_run, merge_method, " +
			"release_impact (level, label_written), remote_branch_deleted, tag, local (on_target, branch_deleted) and warnings. " +
			"Nothing is printed on stdout when it stops before the merge, and the exit code says it failed. Once the merge is done the document is printed even if a later step fails, " +
			"and then warnings says what is left; a failed tag is also an error.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if c.Flags().Changed("timeout") && !auto {
				return errors.New("--timeout only goes with --auto")
			}
			if timeout <= 0 {
				return errors.New("--timeout must be longer than zero")
			}
			chosen, err := bumpFlag(major, minor, patch, noBump)
			if err != nil {
				return err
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
			if chosen != nil && !countsForRelease(parsed.Kind) {
				return fmt.Errorf("%s only goes with a feature, bugfix or chore PR, not a %s one", flagOf(*chosen), parsed.Kind)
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
			doc, warned := newFinishJSON(pr, parsed.Def.Merge), &warningLog{to: errOut}
			if asJSON {
				// The document is the only thing on stdout.
				out, errOut = errOut, warned
			}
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
			if _, onLine := check.SupportTarget(pr.Base, cfg.Services); parsed.Kind == "hotfix" && !onLine {
				landing = model.Develop // a hotfix of a support line stays on that line
			}
			tags := parsed.Kind == "release" || parsed.Kind == "hotfix"
			impact, err := planBump(chosen, pr, parsed.Kind)
			if err != nil {
				return err
			}
			if impact.level != nil {
				level := impact.level.String()
				doc.ReleaseImpact.Level = &level
			}
			if dry {
				if err := describeFinish(out, d.Dir, pr, parsed.Def.Merge, landing, tags, impact.dry); err != nil {
					return err
				}
				if asJSON {
					doc.DryRun = true
					return renderFinishJSON(c.OutOrStdout(), doc)
				}
				return nil
			}
			if impact.label != "" {
				// Before the merge: a decision that is not recorded must not be followed by one.
				if err := client.AddLabels(pr.Number, impact.label); err != nil {
					return fmt.Errorf("%w; nothing was merged", err)
				}
				doc.ReleaseImpact.LabelWritten = true
			}
			if impact.line != "" {
				fmt.Fprintln(out, impact.line)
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
			doc.Merged = true

			// From here the merge is done and is never undone: every failure
			// is reported with the command that finishes the job.
			// Leased to the merged head: a push that came after it is kept.
			if err := (gitops.Repo{Dir: d.Dir}).DeleteRemote(pr.Head, pr.HeadSHA); err != nil {
				fmt.Fprintf(errOut, "warning: the remote branch %s was kept, because it moved after the merge or the push was refused; look at it and delete it yourself if nothing there is needed: %s\n", pr.Head, SanitizeError(err.Error()))
			} else {
				fmt.Fprintf(out, "Remote branch %s deleted\n", pr.Head)
				doc.RemoteBranchDeleted = true
			}

			if tags {
				merged, err := client.PullRequest(pr.Number)
				if err == nil && !merged.Merged {
					err = errors.New("the API does not report the PR as merged yet")
				}
				var tagged tagResult
				if err == nil {
					tagged, err = tagRelease(out, errOut, client, merged, false)
				}
				if tagged.TagExists {
					doc.Tag = &tagged.Tag
				}
				if err != nil {
					err = fmt.Errorf("PR #%d is merged, but tagging failed: %w; run: gh mate tag --pr %d", pr.Number, err, pr.Number)
					if asJSON {
						// What was done is still worth knowing, and what is left is in warnings.
						doc.Warnings = append(warned.lines, SanitizeError(err.Error()))
						if rerr := renderFinishJSON(c.OutOrStdout(), doc); rerr != nil {
							return rerr
						}
					}
					return err
				}
			}

			doc.Local = landLocally(errOut, out, d.Dir, pr, landing)
			if asJSON {
				doc.Warnings = append(doc.Warnings, warned.lines...)
				return renderFinishJSON(c.OutOrStdout(), doc)
			}
			return nil
		},
	}
	c.Flags().IntVar(&number, "pr", 0, "number of the pull request (default: the open PR of the current branch)")
	c.Flags().BoolVar(&unreviewed, "unreviewed", false, "merge without an approving review (a requested change still stops it)")
	c.Flags().BoolVar(&noChecks, "no-checks", false, "merge a commit that has no checks (a failed, running or required check still stops it)")
	c.Flags().BoolVar(&auto, "auto", false, "wait for the checks to pass, then finish")
	c.Flags().DurationVar(&timeout, "timeout", defaultTimeout, "how long --auto waits before giving up")
	c.Flags().BoolVar(&major, "major", false, "the merge moves the major version of the next release")
	c.Flags().BoolVar(&minor, "minor", false, "the merge moves the minor version of the next release")
	c.Flags().BoolVar(&patch, "patch", false, "the merge moves the patch version of the next release")
	c.Flags().BoolVar(&noBump, "no-bump", false, "the merge does not move the version of the next release")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document on stdout, and the progress on stderr, for scripts, CI and agents")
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
func landLocally(warn, out io.Writer, dir string, pr ghapi.PullRequest, landing string) finishJSONLocal {
	r := gitops.Repo{Dir: dir}
	cur, err := currentBranch(dir)
	if err != nil || cur != pr.Head {
		// Not on the branch: there is nothing to leave. A stale local copy
		// is still removed, if it has nothing unmerged.
		return finishJSONLocal{BranchDeleted: deleteLocal(warn, out, r, pr)}
	}
	if err := r.Clean(); err != nil {
		fmt.Fprintf(warn, "warning: the clone has uncommitted changes, so it was left on %s; switch to %s and update it yourself\n", pr.Head, landing)
		return finishJSONLocal{}
	}
	if err := r.Fetch(landing); err != nil {
		fmt.Fprintf(warn, "warning: could not fetch %s: %s\n", landing, SanitizeError(err.Error()))
		return finishJSONLocal{}
	}
	if held, herr := heldNote(r, landing); herr == nil && held != "" {
		fmt.Fprintf(warn, "warning: the clone was left on %s because %s is %s; switch to %s and update it there\n", pr.Head, landing, held, landing)
		return finishJSONLocal{}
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
		return finishJSONLocal{}
	}
	fmt.Fprintf(out, "Clone is on %s, up to date\n", landing)
	return finishJSONLocal{OnTarget: true, BranchDeleted: deleteLocal(warn, out, r, pr)}
}

func deleteLocal(warn, out io.Writer, r gitops.Repo, pr ghapi.PullRequest) bool {
	if held, err := heldNote(r, pr.Head); err == nil && held != "" {
		fmt.Fprintf(warn, "warning: local branch %s was kept: it is %s\n", pr.Head, held)
		return false
	}
	if err := r.DeleteLocal(pr.Head, pr.HeadSHA); err != nil {
		fmt.Fprintf(warn, "warning: %s\n", SanitizeError(err.Error()))
		return false
	}
	fmt.Fprintf(out, "Local branch %s deleted\n", pr.Head)
	return true
}

// bumpFlag is the level the user asked for, if any. Two at once is an error, said
// before anything is read.
func bumpFlag(major, minor, patch, none bool) (*bump.Level, error) {
	var chosen []bump.Level
	for flag, level := range map[*bool]bump.Level{&major: bump.Major, &minor: bump.Minor, &patch: bump.Patch, &none: bump.None} {
		if *flag {
			chosen = append(chosen, level)
		}
	}
	switch len(chosen) {
	case 0:
		return nil, nil
	case 1:
		return &chosen[0], nil
	}
	return nil, errors.New("choose one of --major, --minor, --patch and --no-bump")
}

func flagOf(l bump.Level) string {
	if l == bump.None {
		return "--no-bump"
	}
	return "--" + l.String()
}

// countsForRelease says whether the PRs of this kind are part of what a release
// takes its version from: the ones merged into develop.
func countsForRelease(kind string) bool {
	return kind == "feature" || kind == "bugfix" || kind == "chore"
}

// bumpPlan is what finish does about the version: the label to write before it
// merges (none when nothing is to be written) and what it says.
type bumpPlan struct {
	label string      // written before the merge; "" when there is nothing to write
	line  string      // said before the merge
	dry   string      // said by --dry-run
	level *bump.Level // what the merge moves; nil when the PR is not part of the decision
}

// planBump decides what to write and say. A label the PR already has is its
// decision and is left alone; a flag that contradicts it is refused, because
// the higher of the two would win and the flag would lie.
func planBump(chosen *bump.Level, pr ghapi.PullRequest, kind string) (bumpPlan, error) {
	if !countsForRelease(kind) {
		return bumpPlan{}, nil
	}
	existing, has := bump.Explicit(pr.Labels)
	switch {
	case chosen != nil && has && existing != *chosen:
		return bumpPlan{}, fmt.Errorf("PR #%d already has the label %s, which does not agree with %s; remove that label on GitHub first, or leave the flag out",
			pr.Number, bump.Label(existing), flagOf(*chosen))
	case chosen != nil && has:
		line := fmt.Sprintf("PR #%d already has %s", pr.Number, bump.Label(existing))
		return bumpPlan{line: line, dry: line, level: &existing}, nil
	case chosen != nil:
		label := bump.Label(*chosen)
		return bumpPlan{label: label, line: fmt.Sprintf("Labelled PR #%d %s", pr.Number, label), dry: fmt.Sprintf("Would label PR #%d %s", pr.Number, label), level: chosen}, nil
	case has:
		line := fmt.Sprintf("Release impact: %s (label %s)", existing, bump.Label(existing))
		return bumpPlan{line: line, dry: line, level: &existing}, nil
	}
	def := bump.Default(pr.Head)
	line := fmt.Sprintf("Release impact: %s (the default of a %s branch; --major, --minor, --patch or --no-bump change it)", def, kind)
	return bumpPlan{line: line, dry: line, level: &def}, nil
}
