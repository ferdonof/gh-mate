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
	"gh-flow/internal/plan"
)

func newStart(d Deps) *cobra.Command {
	var jira, title string
	c := &cobra.Command{
		Use:   "start <type> <name> | start release [<service>] <major|minor|patch>",
		Short: "Start a branch of the Gitflow model and open its draft PR",
		Long: "Starts a feature, bugfix, chore or hotfix branch (gh flow start feature login --jira PROJ-31), or a release " +
			"(gh flow start release billing minor, where the argument is the INCREMENT and the version is computed from the latest <service>/X.Y.Z tag).\n\n" +
			"It creates the branch from its base, adds an empty commit (GitHub rejects a PR with no commits), pushes it and opens a draft PR with the right target and label. " +
			"It is safe to repeat: whatever already exists is reused, and only what is missing is created.\n\n" +
			"The working tree must have no uncommitted changes to tracked files; gh flow never stashes for you. " +
			"The parameters in .gh-flow are read from the develop branch.",
		Args: cobra.MinimumNArgs(1),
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
			data, _, err := client.File(".gh-flow", model.Develop)
			if err != nil {
				return err
			}
			cfg, err := config.Parse(data)
			if err != nil {
				return err
			}
			p, err := plan.Build(plan.Input{Kind: args[0], Args: args[1:], Jira: jira, Title: title, Config: cfg, Tags: client.Tags})
			if err != nil {
				return err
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

			created, err := prepareBranch(gitops.Repo{Dir: d.Dir}, p)
			if err != nil {
				return err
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
			fmt.Fprintf(out, "Next: do your work, push, and validate it with: gh flow check\n")
			return nil
		},
	}
	c.Flags().StringVar(&jira, "jira", "", "Jira key of the card, such as PROJ-31 (required for feature, bugfix and hotfix)")
	c.Flags().StringVar(&title, "title", "", "PR title (default: derived from the branch name)")
	return c
}

// prepareBranch leaves the clone on the branch of the plan, with at least one
// commit over its base, pushed. It reports whether the branch was new. Each
// step is safe to repeat, so a run that died halfway is finished by the next.
func prepareBranch(r gitops.Repo, p plan.Plan) (created bool, err error) {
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
		return false, fmt.Errorf("%w\n(gh flow uses your gh token for the API, but git pushes with its own credentials: run \"gh auth setup-git\" or use an SSH remote; the branch is created locally, run the same command again once git can push)", err)
	}
	return created, nil
}
