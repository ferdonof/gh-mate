package cmd

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/config"
	"gh-mate/internal/finish"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
	"gh-mate/internal/release"
)

func newStatus(d Deps) *cobra.Command {
	c := &cobra.Command{
		Use:   "status",
		Short: "Show where the current branch stands in the Gitflow lifecycle",
		Long: "Shows, for the current branch: its type, base and target; its pull request (draft or ready, and the URL); " +
			"the checks, the checks the target branch requires that are missing or have not passed, and the review decision; the commits it is ahead of and behind origin/<target>; " +
			"and a warning if the PR is a merged release/* or hotfix/* whose tag does not exist yet.\n\n" +
			"It only reads: nothing is written or changed.",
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
			branch, err := currentBranch(d.Dir)
			if err != nil {
				return err
			}
			parsed, err := model.Parse(branch)
			if err != nil {
				return fmt.Errorf("%w (branches are named <type>/<name>)", err)
			}
			out := c.OutOrStdout()
			def := parsed.Def
			fmt.Fprintf(out, "Branch %s (%s): from %s, into %s\n", Sanitize(branch), parsed.Kind, orNone(def.Base), def.Target)

			pr, err := client.PullRequestForBranch(branch)
			merged := false
			switch {
			case errors.Is(err, ghapi.ErrNoPullRequest):
				pr, err = client.MergedPullRequestForBranch(branch)
				merged = err == nil
				if errors.Is(err, ghapi.ErrNoPullRequest) {
					fmt.Fprintln(out, "There is no open or merged pull request for this branch")
					position(c.ErrOrStderr(), out, d.Dir, branch, def.Target)
					return nil
				}
			}
			if err != nil {
				return err
			}

			switch {
			case merged:
				fmt.Fprintf(out, "PR #%d: merged into %s: %s\n", pr.Number, pr.Base, Sanitize(pr.URL))
			case pr.Draft:
				fmt.Fprintf(out, "PR #%d: draft: %s\n", pr.Number, Sanitize(pr.URL))
			default:
				fmt.Fprintf(out, "PR #%d: ready for review: %s\n", pr.Number, Sanitize(pr.URL))
			}

			if !merged {
				if want := expectedTarget(client, pr, def.Target); want != "" && pr.Base != want {
					fmt.Fprintf(out, "Warning: PR #%d goes into %q, but a %s branch goes into %s; see gh mate check\n", pr.Number, Sanitize(pr.Base), parsed.Kind, want)
				}
				// The position is local: show it even if the API calls fail.
				err := printChecksAndReview(out, client, pr)
				position(c.ErrOrStderr(), out, d.Dir, branch, def.Target)
				return err
			}
			if parsed.Kind == "release" || parsed.Kind == "hotfix" {
				tagStatus(out, client, pr)
			}
			position(c.ErrOrStderr(), out, d.Dir, branch, def.Target)
			return nil
		},
	}
	return c
}

// expectedTarget is the real branch a PR of this kind must go into. The name of
// main comes from the configuration; "" when it cannot be read, so nothing is
// claimed about a mismatch.
func expectedTarget(client *ghapi.Client, pr ghapi.PullRequest, symbolic string) string {
	if symbolic != model.Main {
		return symbolic
	}
	data, _, err := client.File(".gh-mate", pr.Base)
	if err != nil {
		return ""
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return ""
	}
	return model.ResolveBranch(symbolic, cfg.Main)
}

func orNone(s string) string {
	if s == "" {
		return "(created by CI)"
	}
	return s
}

func printChecksAndReview(out io.Writer, client *ghapi.Client, pr ghapi.PullRequest) error {
	// An unreadable rule fails the command, after the rest was shown.
	var rulesErr error
	if pr.HeadSHA == "" {
		fmt.Fprintln(out, "Checks: unknown (the head commit is not readable)")
	} else {
		checks, err := client.Checks(pr.HeadSHA)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Checks: %s\n", countChecks(checks))
		for _, ch := range checks {
			fmt.Fprintf(out, "  %s: %s\n", Sanitize(ch.Name), checkState(ch))
		}
		var required []finish.Required
		required, rulesErr = requiredChecks(client, pr.Base)
		if rulesErr == nil {
			var attributed []ghapi.Check
			if attributed, rulesErr = attribute(client, pr.HeadSHA, required, checks); rulesErr == nil {
				for _, line := range finish.Unmet(required, gateChecks(attributed)) {
					fmt.Fprintf(out, "  %s\n", line)
				}
			}
		}
	}
	lines, err := reviewLines(client, pr)
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Fprintf(out, "Review: %s\n", line)
	}
	return rulesErr
}

// countChecks summarizes the checks of a commit.
func countChecks(checks []ghapi.Check) string {
	if len(checks) == 0 {
		return "none"
	}
	var passed, failed, running int
	for _, ch := range checks {
		switch {
		case !ch.Done:
			running++
		case ch.Conclusion == "success" || ch.Conclusion == "neutral" || ch.Conclusion == "skipped":
			passed++
		default:
			failed++
		}
	}
	return fmt.Sprintf("%d passed, %d failed, %d running", passed, failed, running)
}

// checkState is how one check ended, or that it has not.
func checkState(ch ghapi.Check) string {
	switch {
	case !ch.Done:
		return "running"
	case ch.Conclusion == "success":
		return "passed"
	case ch.Conclusion == "":
		return "no conclusion"
	}
	return Sanitize(ch.Conclusion)
}

// reviewLines is the review decision of a PR: who asked for changes, one line
// each, or how many approved its head.
func reviewLines(client *ghapi.Client, pr ghapi.PullRequest) ([]string, error) {
	reviews, err := client.Reviews(pr.Number)
	if err != nil {
		return nil, err
	}
	var rs []finish.Review
	for _, r := range reviews {
		rs = append(rs, finish.Review{User: r.User, State: r.State, Commit: r.Commit, Association: r.Association})
	}
	approvals, changes := finish.Reviewed(rs, pr.HeadSHA)
	switch {
	case len(changes) > 0:
		var lines []string
		for _, u := range changes {
			lines = append(lines, fmt.Sprintf("changes requested by %q", u))
		}
		return lines, nil
	case approvals > 0:
		return []string{fmt.Sprintf("approved by %d", approvals)}, nil
	}
	return []string{"none yet"}, nil
}

// position says how far the branch is from its target. A failed fetch is only
// a note: the rest of the status does not depend on it.
func position(warn, out io.Writer, dir, branch, target string) {
	r := gitops.Repo{Dir: dir}
	if err := r.Fetch(target); err != nil {
		fmt.Fprintf(warn, "note: could not fetch %s, so the position is unknown: %s\n", target, SanitizeError(err.Error()))
		return
	}
	ahead, behind, err := r.AheadBehind(branch, target)
	if err != nil {
		fmt.Fprintf(warn, "note: could not compare with %s: %s\n", target, SanitizeError(err.Error()))
		return
	}
	fmt.Fprintf(out, "Commits: %d ahead, %d behind origin/%s\n", ahead, behind, target)
}

// tagStatus warns while a merged release or hotfix has no tag on its merge commit.
func tagStatus(out io.Writer, client *ghapi.Client, pr ghapi.PullRequest) {
	data, _, err := client.File(".gh-mate", pr.Base)
	var cfg config.Config
	if err == nil {
		cfg, err = config.Parse(data)
	}
	var res release.Result
	if err == nil {
		res, err = release.Decide(release.Input{
			PR:     release.PR{Head: pr.Head, Base: pr.Base, Merged: pr.Merged, MergeSHA: pr.MergeSHA, Labels: pr.Labels},
			Config: cfg,
			Tags: func(prefix string) ([]release.Tag, error) {
				refs, err := client.TagRefs(prefix)
				if err != nil {
					return nil, err
				}
				tags := make([]release.Tag, len(refs))
				for i, r := range refs {
					tags[i] = release.Tag{Name: r.Name, SHA: r.SHA}
				}
				return tags, nil
			},
		})
	}
	switch {
	case err != nil:
		fmt.Fprintf(out, "Warning: cannot tell whether the tag exists: %s\n", SanitizeError(err.Error()))
	case res.AlreadyTagged:
		fmt.Fprintf(out, "Tag %s is on the merge commit\n", res.Tag)
	default:
		fmt.Fprintf(out, "Warning: the tag %s does not exist yet; run: gh mate tag --pr %d\n", res.Tag, pr.Number)
	}
}
