package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/dashboard"
	"gh-mate/internal/finish"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
)

func newDashboard(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "dashboard",
		Short: "List your branches and pull requests and act on them",
		Long: "Opens a screen with the local branches of the Gitflow model and your open pull requests in this repository (those of the registered account): " +
			"for each one, whether it has no PR, a draft or a ready one, its checks (with the required ones that are not met) and its review. " +
			"A local branch also shows its PR when somebody else opened it.\n\n" +
			"Keys: up and down (or k and j) move, r ready, u update, f finish, a abort, g refresh, q quit.\n\n" +
			"A key runs the same command you would type (ready --pr, finish --pr, update, abort), with the same checks and output, and then the screen comes back. " +
			"finish and abort ask first, and abort asks its own question too. --unreviewed, --no-checks and --yes are never passed for you: " +
			"run the command yourself when you need one. update and abort act only on the checked-out branch, and the dashboard never switches branches for them.\n\n" +
			"It needs a terminal on both stdin and stdout; in scripts use gh mate status.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !d.Interactive {
				return errors.New("gh mate dashboard needs a terminal on stdin and stdout; in scripts use gh mate status")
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
			screen := d.Screen
			if screen == nil {
				screen = func(ctx context.Context, m dashboard.Model) (dashboard.Model, error) {
					return dashboard.Run(ctx, m, d.In, c.OutOrStdout())
				}
			}
			load := func() dashboard.Snapshot { return readDashboard(client, b, d.Dir) }
			in := byteReader{d.In}
			selected := ""
			for {
				m, err := screen(c.Context(), dashboard.New(load, selected))
				if err != nil {
					return err
				}
				request, chosen := m.Request()
				if !chosen {
					return nil
				}
				selected = m.Selected()
				if err := runChosen(c, d, in, request); err != nil {
					fmt.Fprintln(c.ErrOrStderr(), SanitizeError(err.Error()))
				}
				// The screen would cover what the command said.
				fmt.Fprint(c.OutOrStdout(), "\nPress Enter to return to the dashboard ")
				if _, err := bufio.NewReader(in).ReadString('\n'); err != nil {
					return nil
				}
			}
		},
	}
}

// byteReader hands out one byte per read, so a prompt that buffers its input
// cannot swallow what was typed for the next one.
type byteReader struct{ r io.Reader }

func (b byteReader) Read(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	return b.r.Read(p)
}

// runChosen runs a command chosen on the screen as if it had been typed: a new
// root, so the account is verified again and every guard of the command runs.
func runChosen(c *cobra.Command, d Deps, in io.Reader, request dashboard.Request) error {
	if request.Branch != "" {
		// Another terminal may have switched since the list was read.
		if now, err := currentBranch(d.Dir); err != nil || now != request.Branch {
			return fmt.Errorf("%s is no longer checked out; nothing was done", Sanitize(request.Branch))
		}
	}
	d.In = in
	root := NewRoot(d)
	root.SetArgs(request.Args)
	root.SetIn(in)
	root.SetOut(c.OutOrStdout())
	root.SetErr(c.ErrOrStderr())
	return root.ExecuteContext(c.Context())
}

// readDashboard lists the local branches of the model and the open PRs of the
// account. Whatever cannot be read is reported, never left looking empty.
func readDashboard(client *ghapi.Client, b account.Binding, dir string) dashboard.Snapshot {
	var s dashboard.Snapshot
	failed := func(err error) { s.Errors = append(s.Errors, err.Error()) }
	repo := gitops.Repo{Dir: dir}
	current, err := repo.Current()
	if err != nil {
		failed(fmt.Errorf("cannot read the current branch: %w", err))
	}
	branches, err := repo.LocalBranches()
	if err != nil {
		failed(fmt.Errorf("cannot list the local branches: %w", err))
	}
	prs, prErr := client.OpenPullRequests()
	if prErr != nil {
		failed(prErr)
	}

	required := map[string]requiredRead{}
	here := func(pr ghapi.PullRequest) bool { return strings.EqualFold(pr.HeadRepo, b.Repo) }
	listed := map[int]bool{}
	for _, branch := range branches {
		parsed, err := model.Parse(branch)
		if err != nil || parsed.Kind == model.Develop {
			continue
		}
		found := false
		for _, pr := range prs {
			if pr.Head == branch && here(pr) {
				found, listed[pr.Number] = true, true
				s.Rows = append(s.Rows, prRow(client, pr, required))
				s.Rows[len(s.Rows)-1].Current = branch == current
			}
		}
		if !found {
			row := dashboard.Row{Branch: branch, Current: branch == current, State: "no open PR"}
			if prErr != nil {
				row.State = "PR unknown"
			}
			s.Rows = append(s.Rows, row)
		}
	}
	for _, pr := range prs {
		if !listed[pr.Number] && strings.EqualFold(pr.Author, b.Login) {
			row := prRow(client, pr, required)
			row.Fork = !here(pr)
			row.Current = !row.Fork && pr.Head == current
			s.Rows = append(s.Rows, row)
		}
	}
	return s
}

// requiredRead keeps one read of the rules of a branch, failed or not.
type requiredRead struct {
	checks []finish.Required
	err    error
}

// prRow reads the checks and the review of a PR.
func prRow(client *ghapi.Client, pr ghapi.PullRequest, rules map[string]requiredRead) dashboard.Row {
	row := dashboard.Row{Branch: pr.Head, Base: pr.Base, Number: pr.Number, Title: pr.Title, Author: pr.Author, URL: pr.URL, State: "ready"}
	if pr.Draft {
		row.State = "draft"
	}
	failed := func(err error) { row.Errors = append(row.Errors, err.Error()) }

	if pr.HeadSHA == "" {
		row.Checks = "unknown (the head commit is not readable)"
	} else if checks, err := client.Checks(pr.HeadSHA); err != nil {
		row.Checks = "error"
		failed(err)
	} else {
		row.Checks = countChecks(checks)
		read, ok := rules[pr.Base]
		if !ok {
			read.checks, read.err = requiredChecks(client, pr.Base)
			rules[pr.Base] = read
		}
		if read.err == nil {
			checks, read.err = attribute(client, pr.HeadSHA, read.checks, checks)
		}
		if read.err != nil {
			row.Checks += ", required unknown"
			failed(read.err)
		} else if row.Unmet = finish.Unmet(read.checks, gateChecks(checks)); len(row.Unmet) > 0 {
			row.Checks += fmt.Sprintf(", %d required not met", len(row.Unmet))
		}
	}
	if lines, err := reviewLines(client, pr); err != nil {
		row.Review = "error"
		failed(err)
	} else {
		row.Review = strings.Join(lines, "; ")
	}
	return row
}
