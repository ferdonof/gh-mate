package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/changelog"
	"gh-mate/internal/config"
	"gh-mate/internal/form"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
	"gh-mate/internal/plan"
)

func newStart(d Deps) *cobra.Command {
	var title string
	var branchOnly, dry, noInteractive bool
	c := &cobra.Command{
		Use:   "start [--dry-run] [<type> <name in words>] | start [--dry-run] release [<service>] <major|minor|patch>",
		Short: "Start a branch of the Gitflow model and open its draft PR",
		Long: "Starts a feature, bugfix, chore or hotfix branch, or a release. Write the name in words: " +
			"gh mate start feature/create login system (or: start feature create login system) makes the branch " +
			"feature/create-login-system and a PR titled \"Create login system\". Quote the name if it has characters your shell reads. " +
			"For a release " +
			"(gh mate start release billing minor, where the argument is the INCREMENT and the version is computed from the latest <service>/X.Y.Z tag).\n\n" +
			"With --branch-only it only creates the local branch; run the same command without it to open the PR.\n\n" +
			"Otherwise it creates the branch from its base, adds an empty commit (GitHub rejects a PR with no commits), pushes it and opens a draft PR with the right target and label. " +
			"It is safe to repeat: whatever already exists is reused, and only what is missing is created.\n\n" +
			"The working tree must have no uncommitted changes to tracked files; gh mate never stashes for you. " +
			"When .gh-mate declares commits.convention, the title of a feature, bugfix, chore or hotfix starts with the prefix of its type (feat, fix, chore, fix). " +
			"The parameters in .gh-mate are read from the develop branch.\n\n" +
			"In a terminal, when the type, the name, the service or the increment is missing, a form asks for it and shows the branch it will make; " +
			"Esc or Ctrl-C cancels and changes nothing. With --no-interactive, or outside a terminal, nothing is ever asked.",
		Args: func(c *cobra.Command, args []string) error {
			if d.Interactive && !noInteractive {
				return nil // the form asks for what is missing
			}
			return cobra.MinimumNArgs(1)(c, args)
		},
		RunE: func(c *cobra.Command, args []string) error {
			b, ok := account.FromContext(c.Context())
			rest, okRest := restFrom(c.Context())
			if !ok || !okRest {
				return errors.New("internal error: the verified connection is missing")
			}
			client, err := ghapi.New(rest, b.Repo)
			if err != nil {
				return err
			}

			// Everything that can be decided without touching the clone is
			// decided first, so bad input changes nothing.
			data, _, err := client.File(".gh-mate", model.Develop)
			if err != nil {
				return err
			}
			cfg, err := config.Parse(data)
			if err != nil {
				return err
			}
			ask := form.Options{Args: args, Title: title, BranchOnly: branchOnly, Config: cfg, Tags: client.Tags,
				Clean: Sanitize, In: d.In, Out: c.OutOrStdout()}
			if d.Interactive && !noInteractive && form.Missing(ask) {
				if args, err = form.Run(c.Context(), ask); err != nil {
					return err
				}
			}
			p, err := plan.Build(plan.Input{Kind: args[0], Args: args[1:], Title: title, Config: cfg, Tags: client.Tags})
			if err != nil {
				return err
			}
			if branchOnly {
				if p.Def.Kind == "release" {
					return errors.New("a release needs its changelog and its PR; --branch-only is not for releases")
				}
				if dry {
					return describeStart(c.OutOrStdout(), gitops.Repo{Dir: d.Dir}, p, ghapi.PullRequest{}, true)
				}
				created, err := switchToBranch(gitops.Repo{Dir: d.Dir}, p)
				if err != nil {
					return err
				}
				how := "already there"
				if created {
					how = "created from " + p.Base
				}
				fmt.Fprintf(c.OutOrStdout(), "Branch %s (%s), local only\nNext: do your work, then open the PR with the same command without --branch-only\n", p.Branch, how)
				return nil
			}

			existing, err := client.PullRequestForBranch(p.Branch)
			switch {
			case err == nil:
				if existing.Base != p.Target {
					return fmt.Errorf("the open PR #%d of %s targets %q, but a %s PR must target %q; close it or fix its base first",
						existing.Number, p.Branch, existing.Base, p.Def.Kind, p.Target)
				}
			case errors.Is(err, ghapi.ErrNoPullRequest):
				existing = ghapi.PullRequest{}
			default:
				return err
			}

			if dry {
				return describeStart(c.OutOrStdout(), gitops.Repo{Dir: d.Dir}, p, existing, false)
			}

			created, err := prepareBranch(gitops.Repo{Dir: d.Dir}, p)
			if err != nil {
				return err
			}

			if p.Def.Kind == "release" {
				if err := writeChangelog(c.ErrOrStderr(), d, client, gitops.Repo{Dir: d.Dir}, p); err != nil {
					return fmt.Errorf("%w (the branch is pushed; run the same command again to finish)", err)
				}
			}

			pr := existing
			if pr.Number == 0 {
				pr, err = client.CreatePullRequest(ghapi.NewPullRequest{Title: p.Title, Body: p.Body, Head: p.Branch, Base: p.Target})
				if err != nil {
					return fmt.Errorf("%w (the branch is pushed; run the same command again to open only the PR)", err)
				}
			}
			if p.Label != "" {
				if err := client.AddLabels(pr.Number, p.Label); err != nil {
					return fmt.Errorf("%w (the PR exists; run the same command again to add the label)", err)
				}
			}

			out := c.OutOrStdout()
			how := "resumed"
			if created {
				how = "created from " + p.Base
			}
			fmt.Fprintf(out, "Branch %s (%s)\n", p.Branch, how)
			state := "already open"
			if existing.Number == 0 {
				state = "draft"
			}
			fmt.Fprintf(out, "PR #%d (%s): %s\n", pr.Number, state, Sanitize(pr.URL))
			fmt.Fprintf(out, "Next: do your work, push, and validate it with: gh mate check\n")
			return nil
		},
	}
	c.Flags().StringVar(&title, "title", "", "PR title (default: the name as you typed it)")
	c.Flags().BoolVar(&branchOnly, "branch-only", false, "only create the local branch: no commit, push or PR")
	c.Flags().BoolVar(&noInteractive, "no-interactive", false, "never ask: fail when an argument is missing")
	addDryRun(c, &dry)
	return c
}

// switchToBranch leaves the clone on the branch of the plan, creating it from
// its base if neither the clone nor origin has it. It reports whether it did.
func switchToBranch(r gitops.Repo, p plan.Plan) (created bool, err error) {
	if err := r.Clean(); err != nil {
		return false, err
	}
	if err := r.Fetch(p.Base); err != nil {
		return false, err
	}
	local, err := r.LocalExists(p.Branch)
	if err != nil {
		return false, err
	}
	remote, err := r.RemoteExists(p.Branch)
	if err != nil {
		return false, err
	}
	switch {
	case local:
		err = r.Switch(p.Branch)
	case remote:
		if err = r.Fetch(p.Branch); err == nil {
			err = r.SwitchRemote(p.Branch)
		}
	default:
		created = true
		err = r.CreateFrom(p.Branch, p.Base)
	}
	if err != nil {
		return false, err
	}
	return created, nil
}

// prepareBranch leaves the clone on the branch of the plan, with at least one
// commit over its base, pushed. It reports whether the branch was new. Each
// step is safe to repeat, so a run that died halfway is finished by the next.
func prepareBranch(r gitops.Repo, p plan.Plan) (created bool, err error) {
	if created, err = switchToBranch(r, p); err != nil {
		return false, err
	}

	ahead, err := r.Ahead(p.Branch, p.Base)
	if err != nil {
		return false, err
	}
	if ahead == 0 {
		if err := r.EmptyCommit("chore: start " + p.Branch); err != nil {
			return false, err
		}
	}
	if err := r.Push(p.Branch); err != nil {
		return false, fmt.Errorf("%w\n(gh mate uses your gh token for the API, but git pushes with its own credentials: run \"gh auth setup-git\" or use an SSH remote; the branch is created locally, run the same command again once git can push)", err)
	}
	return created, nil
}

const (
	changelogFile = "CHANGELOG.md"
	// maxReleaseCommits bounds the commits of one release; more is an error, not a partial changelog.
	maxReleaseCommits = 500
)

// readChangelog reads CHANGELOG.md from the clone. The clone is untrusted: a
// symlink would make gh mate write outside the repository, so only a regular
// file (or none) is accepted.
func readChangelog(dir string) (path, doc string, err error) {
	path = filepath.Join(dir, changelogFile)
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		return path, "", nil
	case err != nil:
		return "", "", err
	case !info.Mode().IsRegular():
		return "", "", fmt.Errorf("%s is not a regular file (a symlink?); gh mate will not write through it", changelogFile)
	case info.Size() > ghapi.MaxChangelogSize:
		return "", "", fmt.Errorf("%s is larger than %d bytes", changelogFile, ghapi.MaxChangelogSize)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- a regular file named by this program inside the clone, checked with Lstat above
	return path, string(data), err
}

// writeChangelog adds the section of the release to CHANGELOG.md, with the PRs
// that are in the release branch and not in the latest tag. Each commit is
// resolved to its PR through the API; a commit that has none is counted and
// reported, never silently dropped. It is safe to repeat.
func writeChangelog(notes io.Writer, d Deps, client *ghapi.Client, r gitops.Repo, p plan.Plan) error {
	path, doc, err := readChangelog(d.Dir)
	if err != nil {
		return err
	}
	version := p.Version.String()
	if changelog.Has(doc, p.Service, version) {
		return nil
	}
	if err := r.FetchTag(p.PreviousTag); err != nil {
		return err
	}
	commits, err := r.CommitsSince(p.PreviousTag, p.Branch, maxReleaseCommits)
	if err != nil {
		return err
	}
	var entries []changelog.Entry
	seen := map[int]bool{}
	without := 0
	for _, sha := range commits {
		prs, err := client.PullsOfCommit(sha)
		if err != nil {
			return err
		}
		found := false
		for _, pr := range prs {
			if !pr.Merged || pr.Base != p.Base || strings.HasPrefix(pr.Head, "automated/") {
				continue
			}
			found = true
			if !seen[pr.Number] {
				seen[pr.Number] = true
				entries = append(entries, changelog.Entry{Number: pr.Number, Head: pr.Head})
			}
		}
		if !found && len(prs) == 0 {
			without++
		}
	}
	if without > 0 {
		fmt.Fprintf(notes, "note: %d commit(s) in this release have no pull request and are not in the changelog\n", without)
	}

	section := changelog.Section(p.Service, version, d.Now().UTC().Format("2006-01-02"), p.PreviousTag, entries)
	if err := os.WriteFile(path, []byte(changelog.Insert(doc, section)), 0o644); err != nil { // #nosec G306 -- a repository file, readable like the rest of the tree
		return err
	}
	if err := r.CommitFile(changelogFile, "docs: changelog for "+p.Branch); err != nil {
		// Leave nothing behind: a staged file would make the rerun refuse a
		// dirty tree, and a written one would make it believe the job is done.
		if derr := r.Discard(changelogFile); derr != nil {
			return fmt.Errorf("%w (and the changelog could not be discarded: %v; run git restore --staged --worktree -- %s)", err, derr, changelogFile)
		}
		return err
	}
	return r.Push(p.Branch)
}
