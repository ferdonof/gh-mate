package cmd

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/changelog"
	"gh-mate/internal/config"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/model"
	"gh-mate/internal/release"
)

func newTag(d Deps) *cobra.Command {
	var number int
	var dry, asJSON bool
	c := &cobra.Command{
		Use:   "tag [--pr <number>] [--dry-run] [--json]",
		Short: "Tag a merged release or hotfix, publish its GitHub Release and open the sync PR",
		Long: "Tags the merge commit of a release/* or hotfix/* PR that is already merged into the main branch, " +
			"publishes the GitHub Release for the tag and opens the automated/sync-* PR from the main branch to develop.\n\n" +
			"The release of a hotfix on a support line never becomes the latest one of the repository.\n\n" +
			"The tag goes on the merge commit, never on the PR branch: after a squash the branch commits are not in the history of main. " +
			"If the version of the branch is no longer the next one, it stops and creates nothing. " +
			"A hotfix gets the next patch; when .gh-mate lists several services, the one its service/<name> label names. " +
			"It is safe to repeat: a tag already on that commit is kept, and each later step is created only if it is missing; " +
			"a tag on any other commit stops it, because gh mate never moves a tag.\n\n" +
			"Without --pr it uses the merged PR of the current branch.\n\n" +
			"With --json stdout holds one JSON document and the progress text goes to stderr: schema (1), dry_run, pull_request (number, head, base, url), tag, " +
			"tag_created, github_release (created, existed or null), sync_pr (number, url, merged, or null), pending (what --dry-run would still do) and warnings. " +
			"Nothing is printed on stdout when it stops before writing anything. Once the tag or the release was created the document is printed even if a later step fails, " +
			"and then the exit code says it failed and warnings says how to finish.",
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

			var pr ghapi.PullRequest
			if c.Flags().Changed("pr") {
				pr, err = client.PullRequest(number)
			} else {
				var branch string
				if branch, err = currentBranch(d.Dir); err != nil {
					return err
				}
				pr, err = client.MergedPullRequestForBranch(branch)
				if errors.Is(err, ghapi.ErrNoPullRequest) {
					return fmt.Errorf("no merged pull request for %q; pass --pr <number>", branch)
				}
			}
			if err != nil {
				return err
			}

			if !asJSON {
				return tagMerged(c.OutOrStdout(), c.ErrOrStderr(), client, pr, dry)
			}
			// The document is the only thing on stdout.
			warned := &warningLog{to: c.ErrOrStderr()}
			doc := newTagJSON(tagJSONPR{Number: pr.Number, Head: pr.Head, Base: pr.Base, URL: pr.URL})
			done, err := tagRelease(c.ErrOrStderr(), warned, client, pr, dry)
			if err != nil && !done.changed() {
				return err
			}
			doc.fill(done)
			doc.DryRun = dry
			doc.Warnings = append(doc.Warnings, warned.lines...)
			if err != nil {
				doc.Warnings = append(doc.Warnings, oneLine(err))
			}
			if rerr := renderTagJSON(c.OutOrStdout(), doc); rerr != nil {
				return rerr
			}
			return err
		},
	}
	c.Flags().IntVar(&number, "pr", 0, "number of the merged pull request (default: the merged PR of the current branch)")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document on stdout, and the progress on stderr, for scripts, CI and agents")
	addDryRun(c, &dry)
	return c
}

// tagMerged tags a PR that is merged into the main branch, publishes its
// GitHub Release and opens the sync PR. Both gh mate tag and gh mate finish use
// it, so a finish that stops after the merge is finished by gh mate tag.
func tagMerged(out, errOut io.Writer, client *ghapi.Client, pr ghapi.PullRequest, dry bool) error {
	_, err := tagRelease(out, errOut, client, pr, dry)
	return err
}

// tagRelease is tagMerged that also says what it did, step by step, even when a
// later step failed: the tag may exist by then.
func tagRelease(out, errOut io.Writer, client *ghapi.Client, pr ghapi.PullRequest, dry bool) (tagResult, error) {
	var done tagResult
	// The parameters come from the branch the PR was merged into.
	data, _, err := client.File(".gh-mate", pr.Base)
	if err != nil {
		return done, err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return done, err
	}

	res, err := release.Decide(release.Input{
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
	if err != nil {
		return done, err
	}
	done.Tag = res.Tag

	again := func(err error) (tagResult, error) {
		return done, fmt.Errorf("%w (what was created stays; run gh mate tag again to finish)", err)
	}

	if dry {
		done.Pending, err = describeTag(out, client, res, cfg.Main, &done)
		return done, err
	}
	if res.AlreadyTagged {
		fmt.Fprintf(out, "Tag %s already exists on the merge commit\n", res.Tag)
		done.TagExists = true
	} else {
		if err := client.CreateTag(res.Tag, res.Commit); err != nil {
			return done, err
		}
		fmt.Fprintf(out, "Tag %s created on %s\n", res.Tag, res.Commit[:12])
		done.TagCreated, done.TagExists = true, true
	}

	exists, err := client.ReleaseExists(res.Tag)
	if err != nil {
		return again(err)
	}
	if exists {
		fmt.Fprintf(out, "GitHub Release %s already exists\n", res.Tag)
		done.Release = "existed"
	} else {
		notes, err := releaseNotes(errOut, client, res)
		if err != nil {
			return again(err)
		}
		if err := client.CreateRelease(res.Tag, releaseName(res), notes, res.Support); err != nil {
			return again(err)
		}
		fmt.Fprintf(out, "GitHub Release %s created\n", res.Tag)
		done.Release = "created"
	}

	if res.Support {
		done.ByHand = true
		fmt.Fprint(out, byHandNote(res))
		return done, nil
	}
	syncPR, err := ensureSyncPR(client, res, cfg.Main)
	if err != nil {
		return again(err)
	}
	done.SyncPR = &syncPR
	state := ""
	if syncPR.Merged {
		state = " is already merged"
	}
	fmt.Fprintf(out, "Sync PR #%d (%s -> %s)%s: %s\n", syncPR.Number, cfg.Main, model.Develop, state, Sanitize(syncPR.URL))
	return done, nil
}

// releaseNotes is the CHANGELOG.md section of the version, read at the merge
// commit. A missing file or section falls back to a plain note and says so; a
// file that cannot be read is an error, never a guess.
func releaseNotes(warn io.Writer, client *ghapi.Client, r release.Result) (string, error) {
	data, found, err := client.FileUpTo("CHANGELOG.md", r.Commit, ghapi.MaxChangelogSize)
	if err != nil {
		return "", err
	}
	if found {
		if body, ok := changelog.Extract(string(data), r.Service, r.Version.String()); ok && body != "" {
			return body, nil
		}
	}
	fmt.Fprintf(warn, "warning: CHANGELOG.md has no section for %s; the release notes are only its name\n", r.Tag)
	return "Release " + r.Tag, nil
}

func releaseName(r release.Result) string {
	if r.Service == "" {
		return r.Version.String()
	}
	return fmt.Sprintf("%s %s", r.Service, r.Version)
}

// ensureSyncPR makes sure the release reaches develop: it returns the sync PR
// that is open or already merged, and otherwise creates its branch and PR. A
// merged one counts only if it brought this release commit: the branch name
// alone repeats when a version is released again. One closed without merging
// brought nothing.
func ensureSyncPR(client *ghapi.Client, r release.Result, main string) (ghapi.PullRequest, error) {
	pr, err := client.PullRequestForBranch(r.SyncBranch)
	switch {
	case err == nil:
		return pr, nil
	case !errors.Is(err, ghapi.ErrNoPullRequest):
		return ghapi.PullRequest{}, err
	}
	past, err := client.PullRequestsForBranch(r.SyncBranch)
	if err != nil {
		return ghapi.PullRequest{}, err
	}
	for _, p := range past {
		if !p.Merged || p.Base != model.Develop {
			continue
		}
		brought, err := client.Contains(p.HeadSHA, r.Commit)
		if err != nil {
			return ghapi.PullRequest{}, err
		}
		if brought {
			return p, nil
		}
	}
	exists, err := client.BranchExists(r.SyncBranch)
	if err != nil {
		return ghapi.PullRequest{}, err
	}
	if !exists {
		if err := client.CreateBranch(r.SyncBranch, r.Commit); err != nil {
			return ghapi.PullRequest{}, err
		}
	}
	return client.CreatePullRequest(ghapi.NewPullRequest{
		Title: fmt.Sprintf("chore: sync %s into %s after %s", main, model.Develop, r.Tag),
		Body:  fmt.Sprintf("Brings the release commit of %s back into %s.\n\nCreated with gh mate tag.", r.Tag, model.Develop),
		Head:  r.SyncBranch,
		Base:  model.Develop,
		Ready: true,
	})
}

// byHandNote is what a hotfix on a support line says in place of the sync PR: the
// fix reaches develop and main only if the user takes it there.
func byHandNote(res release.Result) string {
	return fmt.Sprintf("No sync PR is opened for %s, a support line: take the fix to develop and main yourself if they need it.\n", res.Base)
}

// describeTag says which of the steps of tagRelease are still to do, reading
// the same things and writing nothing. It returns them, and fills in what already
// exists.
func describeTag(out io.Writer, client *ghapi.Client, res release.Result, main string, done *tagResult) ([]string, error) {
	pending := []string{}
	if res.AlreadyTagged {
		fmt.Fprintf(out, "Tag %s already exists on the merge commit\n", res.Tag)
	} else {
		fmt.Fprintf(out, "Would create the tag %s on %s\n", res.Tag, res.Commit[:12])
		pending = append(pending, stepTag)
	}
	exists, err := client.ReleaseExists(res.Tag)
	if err != nil {
		return nil, err
	}
	if exists {
		fmt.Fprintf(out, "GitHub Release %s already exists\n", res.Tag)
		done.Release = "existed"
	} else {
		fmt.Fprintf(out, "Would publish the GitHub Release %s\n", res.Tag)
		pending = append(pending, stepGitHubRelease)
	}
	if res.Support {
		done.ByHand = true
		fmt.Fprint(out, byHandNote(res)+dryRunDone+"\n")
		return pending, nil
	}
	switch pr, err := client.PullRequestForBranch(res.SyncBranch); {
	case err == nil:
		fmt.Fprintf(out, "Sync PR #%d (%s -> %s) already exists: %s\n", pr.Number, main, model.Develop, Sanitize(pr.URL))
		done.SyncPR = &pr
	case errors.Is(err, ghapi.ErrNoPullRequest):
		// A merged one that brought this commit would also end it; telling the
		// two apart needs the same reads as the real run, so say what is certain.
		fmt.Fprintf(out, "Would open the sync PR %s -> %s, unless an earlier one already brought this release\n", main, model.Develop)
		pending = append(pending, stepSyncPR)
	default:
		return nil, err
	}
	fmt.Fprintln(out, dryRunDone)
	return pending, nil
}
