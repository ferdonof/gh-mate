package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/plan"
)

// changelogWriter is what puts the section of a release or hotfix PR back in
// CHANGELOG.md, once the file is as the target has it.
type changelogWriter func() error

// ownChangelog builds, before anything is touched, what rewrites the section
// that gh mate wrote for this branch. It says false when it cannot be sure it
// is the same section (another kind of branch, a service the PR does not name,
// a version that is no longer the one in the branch name): then the conflict is
// left for a person.
func ownChangelog(c *cobra.Command, d Deps, client *ghapi.Client, repo gitops.Repo, cfg config.Config, pr ghapi.PullRequest, kind, branch string) (changelogWriter, bool) {
	var args []string
	switch kind {
	case "hotfix":
		args = []string{strings.TrimPrefix(branch, "hotfix/")}
		if len(cfg.Services) > 1 {
			service, ok := check.HotfixService(pr.Labels, cfg.Services)
			if !ok {
				return nil, false
			}
			args = append([]string{service}, args...)
		}
	case "release":
		var bump string
		for _, l := range pr.Labels {
			if rest, ok := strings.CutPrefix(l, "release-type/"); ok {
				if bump != "" {
					return nil, false
				}
				bump = rest
			}
		}
		if bump == "" {
			return nil, false
		}
		args = []string{bump}
		if len(cfg.Services) > 0 {
			service, _, _ := strings.Cut(strings.TrimPrefix(branch, "release/"), "-")
			if service == "" || strings.TrimPrefix(branch, "release/") == service {
				return nil, false
			}
			args = []string{service, bump}
		}
	default:
		return nil, false
	}
	// A hotfix for a support line takes its version from that line only.
	on := ""
	if _, ok := check.SupportTarget(pr.Base, cfg.Services); ok && kind == "hotfix" {
		on = pr.Base
	}
	p, err := plan.Build(plan.Input{Kind: kind, Args: args, On: on, Config: cfg, Tags: client.Tags})
	if err != nil || p.Branch != branch {
		return nil, false
	}
	notes := c.ErrOrStderr()
	if kind == "hotfix" {
		if err := p.NextPatch(client.Tags); err != nil {
			return nil, false
		}
		return func() error { return writeHotfixChangelog(notes, d, client, repo, p, pr.Number) }, true
	}
	return func() error { return writeChangelog(notes, d, client, repo, p, cfg.Paths) }, true
}

// healChangelog is called when a rebase or a merge of the target stopped. If
// the only file in conflict is CHANGELOG.md, which gh mate itself wrote the
// section of this branch in, and the same section can be written again, it
// takes the target's copy of the file, merges, writes the section again and
// pushes. Two releases or hotfixes in flight always write at the same place, so
// the second one to land would otherwise need a person for every conflict.
// It reports false, having changed nothing, when it does not apply.
func healChangelog(c *cobra.Command, d Deps, client *ghapi.Client, repo gitops.Repo, cfg config.Config, pr ghapi.PullRequest, kind, branch, target string, out io.Writer) (bool, error) {
	files, err := repo.Conflicted()
	if err != nil || len(files) != 1 || files[0] != changelogFile {
		return false, nil
	}
	write, ok := ownChangelog(c, d, client, repo, cfg, pr, kind, branch)
	if !ok {
		return false, nil
	}
	op, err := repo.InProgress()
	if err != nil {
		return false, nil
	}
	if op == "rebase" {
		// A rebase replays the commits that wrote the section one by one, and
		// may stop on each of them: start over as a merge.
		if err := repo.Abort("rebase"); err != nil {
			return false, err
		}
		if err := repo.Merge(target, fmt.Sprintf("chore: merge %s into %s", target, branch)); err != nil {
			files, cerr := repo.Conflicted()
			if cerr != nil || len(files) != 1 || files[0] != changelogFile {
				if aerr := repo.Abort("merge"); aerr != nil {
					return false, fmt.Errorf("%w (and the merge could not be aborted: %v)", err, aerr)
				}
				return false, fmt.Errorf("origin/%s conflicts with %s in more than %s; nothing was changed: run gh mate update --merge and fix the conflicts", target, branch, changelogFile)
			}
			op = "merge"
		} else {
			op = ""
		}
	}
	if op == "merge" {
		if err := repo.ResolveWithTarget(changelogFile); err != nil {
			return false, fmt.Errorf("could not finish the merge with origin's %s: %w", changelogFile, err)
		}
	}
	// Pushed before the section is written: a release lists its PRs by asking
	// GitHub about each commit, and it does not know the ones that are only here.
	if err := repo.Push(branch); err != nil {
		return false, fmt.Errorf("merged, but the push failed: %w\nonce that is solved run: git push origin %s, then gh mate start again to write the section", err, branch)
	}
	if err := write(); err != nil {
		return false, fmt.Errorf("origin/%s is merged into %s and pushed, but writing the section of this PR again failed: %w\nrun gh mate start again to finish", target, branch, err)
	}
	fmt.Fprintf(out, "%s conflicted with origin/%s in %s: took origin's copy and wrote the section of this PR again; origin/%s merged into %s and pushed\n", branch, target, changelogFile, target, branch)
	return true, nil
}
