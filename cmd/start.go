package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/bump"
	"gh-mate/internal/changelog"
	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/form"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
	"gh-mate/internal/plan"
)

func newStart(d Deps) *cobra.Command {
	var title, on string
	var branchOnly, dry, noInteractive, asJSON bool
	c := &cobra.Command{
		Use:   "start [--dry-run] [<type> <name in words>] | start [--dry-run] hotfix [--on support/<line>] [<service>] <name in words> | start [--dry-run] release [<service>] <major|minor|patch|auto> | start [--dry-run] support [<service>] <line> [--json]",
		Short: "Start a branch of the Gitflow model and open its draft PR (or a support line)",
		Long: "Starts a feature, bugfix, chore or hotfix branch, or a release. Write the name in words: " +
			"gh mate start feature/create login system (or: start feature create login system) makes the branch " +
			"feature/create-login-system and a PR titled \"Create login system\". Quote the name if it has characters your shell reads. " +
			"For a release " +
			"(gh mate start release billing minor, where the argument is the INCREMENT and the version is computed from the latest <service>/X.Y.Z tag). " +
			"With auto the increment is the highest decision of the PRs merged into develop since that tag, the ones the changelog lists: a feature moves minor, a bugfix or hotfix patch and a chore nothing, " +
			"unless gh mate finish recorded another level in the label bump/<level> of the PR. It says what it decided and why before it creates anything, and creates nothing when no PR moves the version. " +
			"A release PR is titled RELEASE vX.Y.Z (RELEASE <service> vX.Y.Z in a monorepo) unless --title says otherwise.\n\n" +
			"When .gh-mate lists several services, a hotfix names its service first (gh mate start hotfix billing fix totals) and its PR gets the label service/<name>, which gh mate tag reads.\n\n" +
			"A hotfix for a support line is started with --on: gh mate start hotfix --on support/1.2 fix totals is cut from origin's support/1.2, its PR goes into it, " +
			"and its version is the next patch of that line (1.2.x), never of the latest tag of the repository.\n\n" +
			"A support branch is the maintenance line of an old version: gh mate start support 1.2 (gh mate start support billing 1.2 with services) publishes support/1.2 on origin " +
			"at the commit of the latest tag 1.2.* (<service>/1.2.* with services). It has no PR, never touches your clone, and is kept as it is if it exists and holds that tag. " +
			"A fix for it is a hotfix started with --on support/1.2. The line carries the CI check of its tag: if that gh mate is older than v0.12.0, update the pin in the first hotfix PR.\n\n" +
			"With --json stdout holds one JSON document and the progress text goes to stderr: schema (1), dry_run, kind, branch, base, target, branch_only, " +
			"resumed (the branch already existed), pull_request (number, url, draft, created, or null), version, previous_tag, service and auto_reason (of a release or a hotfix, else null) and warnings (the notes about the changelog). " +
			"Nothing is printed on stdout when it stops before changing anything. Once the branch exists the document is printed even if a later step fails, " +
			"and then the exit code says it failed and the error says which command finishes the job.\n\n" +
			"A release and a hotfix get their section in the CHANGELOG.md at the repository root, committed and pushed on their branch. " +
			"A release lists the PRs that are in it; with [service \"<name>\"] path = <folder> in .gh-mate, those that touch the folder of the service or no declared folder. " +
			"A hotfix lists its own PR under the next patch version, once the PR is open; without a tag yet it gets no section.\n\n" +
			"With --branch-only it only creates the local branch; run the same command without it to open the PR.\n\n" +
			"Otherwise it creates the branch from its base, adds an empty commit (GitHub rejects a PR with no commits), pushes it and opens a draft PR with the right target and label. " +
			"It is safe to repeat: whatever already exists is reused, and only what is missing is created.\n\n" +
			"The working tree must have no uncommitted changes to tracked files; gh mate never stashes for you. " +
			"When .gh-mate declares commits.convention, the title of a feature, bugfix, chore or hotfix starts with the prefix of its type (feat, fix, chore, fix). " +
			"The parameters in .gh-mate are read from the develop branch.\n\n" +
			"In a terminal, when the type, the name, the service, the increment or the line of a support branch is missing, a form asks for it and shows the branch it will make; " +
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
			out, errOut := c.OutOrStdout(), c.ErrOrStderr()
			warned := &warningLog{to: errOut}
			if asJSON {
				// The document is the only thing on stdout.
				out, errOut = errOut, warned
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
				Clean: Sanitize, In: d.In, Out: out}
			if d.Interactive && !noInteractive && form.Missing(ask) {
				if args, err = form.Run(c.Context(), ask); err != nil {
					return err
				}
			}
			repo := gitops.Repo{Dir: d.Dir}
			auto := func(service, previousTag, base string) (plan.Decision, error) {
				return decideRelease(client, repo, cfg, service, previousTag, base)
			}
			p, err := plan.Build(plan.Input{Kind: args[0], Args: args[1:], Title: title, On: on, Config: cfg, Tags: client.Tags, Auto: auto})
			if err != nil {
				return err
			}
			if p.AutoReason != "" {
				fmt.Fprintln(out, p.AutoReason)
			}
			doc := newStartJSON(p.Def.Kind, p.Branch, p.Base, p.Target)
			doc.BranchOnly = branchOnly
			doc.Version, doc.PreviousTag, doc.Service, doc.AutoReason = nullable(versionText(p)), nullable(p.PreviousTag), nullable(p.Service), nullable(p.AutoReason)
			changed := false
			emit := func(dryRun bool) error {
				if !asJSON {
					return nil
				}
				doc.DryRun = dryRun
				doc.Version, doc.PreviousTag = nullable(versionText(p)), nullable(p.PreviousTag)
				doc.Warnings = append(doc.Warnings, warned.lines...)
				return renderStartJSON(c.OutOrStdout(), doc)
			}
			// Once the branch exists the document is still worth printing, with
			// what is left to do.
			failed := func(err error) error {
				if asJSON && changed {
					doc.Version, doc.PreviousTag = nullable(versionText(p)), nullable(p.PreviousTag)
					doc.Warnings = append(warned.lines, oneLine(err))
					if rerr := renderStartJSON(c.OutOrStdout(), doc); rerr != nil {
						return rerr
					}
				}
				return err
			}
			if p.Def.Kind == "support" {
				if branchOnly {
					return errors.New("a support branch has no PR, so --branch-only does not apply to it")
				}
				existed, err := startSupport(out, gitops.Repo{Dir: d.Dir}, p, dry)
				if err != nil {
					return err
				}
				if !dry {
					noteLineCheck(errOut, client, p.Branch)
				}
				doc.Resumed = &existed
				changed = !existed && !dry
				return emit(dry)
			}
			if p.OnLine {
				// Read before anything is written: a line that is not there is not made up.
				repo := gitops.Repo{Dir: d.Dir}
				exists, err := repo.RemoteExists(p.Base)
				if err != nil {
					return err
				}
				if !exists {
					create := "gh mate start support " + p.Line.String()
					if p.Service != "" {
						create = "gh mate start support " + p.Service + " " + p.Line.String()
					}
					return fmt.Errorf("%s does not exist on origin; create it first with: %s", p.Base, create)
				}
			}
			other := model.Develop
			if p.Base == model.Develop {
				other = cfg.Main
			}
			// A release is exempt: update merges the main branch into it, and
			// that is where it is going anyway.
			if p.Def.Kind != "release" {
				if err := fromItsBase(gitops.Repo{Dir: d.Dir}, p, other); err != nil {
					return err
				}
			}
			if branchOnly {
				if p.Def.Kind == "release" {
					return errors.New("a release needs its changelog and its PR; --branch-only is not for releases")
				}
				if dry {
					if err := describeStart(out, gitops.Repo{Dir: d.Dir}, p, ghapi.PullRequest{}, true); err != nil {
						return err
					}
					return emit(true)
				}
				created, err := switchToBranch(gitops.Repo{Dir: d.Dir}, p)
				if err != nil {
					return err
				}
				how := "already there"
				if created {
					how = "created from " + p.Base
				}
				resumed := !created
				doc.Resumed = &resumed
				fmt.Fprintf(out, "Branch %s (%s), local only\nNext: do your work, then open the PR with the same command without --branch-only\n", p.Branch, how)
				return emit(false)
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
			// The branch does not carry the service: the PR of a hotfix with the
			// same name could be another service's.
			if p.ServiceLabel != "" {
				for _, l := range check.ServiceLabels(existing.Labels) {
					if !strings.EqualFold(l, p.ServiceLabel) {
						return fmt.Errorf("the open PR #%d of %s has the label %q, not %s; use another name for this hotfix, or fix the label if it is wrong", existing.Number, p.Branch, l, p.ServiceLabel)
					}
				}
			}
			// Read before anything is written: tags that cannot be read stop here.
			if p.Def.Kind == "hotfix" {
				if err := sameServices(client, cfg, p.Service); err != nil {
					return err
				}
				if err := p.NextPatch(client.Tags); err != nil {
					return err
				}
			}
			// A changelog that cannot be written stops before the push and the PR.
			if p.Def.Kind == "release" || (p.Def.Kind == "hotfix" && p.PreviousTag != "") {
				if err := changelogWritable(gitops.Repo{Dir: d.Dir}); err != nil {
					return err
				}
			}

			if existing.Number == 0 {
				template, err := prTemplate(client, p.Target)
				if err != nil {
					return err
				}
				switch {
				case template == "":
				case p.Def.Kind == "release":
					p.Body += "\n\n" + template // it says which version this is
				default:
					p.Body = template
				}
			}

			if dry {
				if err := describeStart(out, gitops.Repo{Dir: d.Dir}, p, existing, false); err != nil {
					return err
				}
				return emit(true)
			}

			created, err := prepareBranch(gitops.Repo{Dir: d.Dir}, p)
			if err != nil {
				return err
			}
			changed = true
			resumed := !created
			doc.Resumed = &resumed

			if p.Def.Kind == "release" {
				if err := writeChangelog(errOut, d, client, gitops.Repo{Dir: d.Dir}, p, cfg.Paths); err != nil {
					return failed(fmt.Errorf("%w (the branch is pushed; run the same command again to finish)", err))
				}
			}

			pr := existing
			if pr.Number == 0 {
				pr, err = client.CreatePullRequest(ghapi.NewPullRequest{Title: p.Title, Body: p.Body, Head: p.Branch, Base: p.Target})
				if err != nil {
					return failed(fmt.Errorf("%w (the branch is pushed; run the same command again to open only the PR)", err))
				}
			}
			doc.PullRequest = &startJSONPR{Number: pr.Number, URL: pr.URL, Draft: existing.Number == 0 || pr.Draft, Created: existing.Number == 0}
			if labels := p.Labels(); len(labels) > 0 {
				if err := client.AddLabels(pr.Number, labels...); err != nil {
					return failed(fmt.Errorf("%w (the PR exists; run the same command again to add the label)", err))
				}
			}
			// After the PR exists, so the section can list it.
			if p.Def.Kind == "hotfix" {
				if err := writeHotfixChangelog(errOut, d, client, gitops.Repo{Dir: d.Dir}, p, pr.Number); err != nil {
					return failed(fmt.Errorf("%w (PR #%d is open; run the same command again to finish)", err, pr.Number))
				}
			}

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
			return emit(false)
		},
	}
	c.Flags().StringVar(&on, "on", "", "for a hotfix: the support branch it is for, such as support/1.2 (default: the main branch)")
	c.Flags().StringVar(&title, "title", "", "PR title (default: the name as you typed it)")
	c.Flags().BoolVar(&branchOnly, "branch-only", false, "only create the local branch: no commit, push or PR")
	c.Flags().BoolVar(&asJSON, "json", false, "print the result as one JSON document on stdout, and the progress on stderr, for scripts, CI and agents")
	c.Flags().BoolVar(&noInteractive, "no-interactive", false, "never ask: fail when an argument is missing")
	addDryRun(c, &dry)
	return c
}

// prTemplate is the repository's pull request template on branch, "" if it has
// none. GitHub does not apply it to a PR opened through the API.
func prTemplate(client *ghapi.Client, branch string) (string, error) {
	for _, dir := range []string{".github/", "", "docs/"} {
		for _, name := range []string{"pull_request_template.md", "PULL_REQUEST_TEMPLATE.md"} {
			data, found, err := client.File(dir+name, branch)
			if err != nil {
				return "", err
			}
			if found {
				return string(data), nil
			}
		}
	}
	return "", nil
}

// fromItsBase refuses to resume a branch that carries commits of the other base:
// its PR would take that work into a branch it was never meant to reach.
func fromItsBase(r gitops.Repo, p plan.Plan, other string) error {
	local, err := r.LocalExists(p.Branch)
	if err != nil {
		return err
	}
	remote, err := r.RemoteExists(p.Branch)
	if err != nil || (!local && !remote) {
		return err
	}
	if has, err := r.RemoteExists(other); err != nil || !has {
		return err
	}
	for _, b := range []string{p.Base, other} {
		if err := r.Fetch(b); err != nil {
			return err
		}
	}
	// Both copies: either one may carry what the other does not.
	var copies []bool // true for origin's
	if local {
		copies = append(copies, false)
	}
	if remote {
		if err := r.Fetch(p.Branch); err != nil {
			return err
		}
		copies = append(copies, true)
	}
	for _, onOrigin := range copies {
		n, err := r.Foreign(p.Branch, onOrigin, p.Base, other)
		if err != nil {
			return err
		}
		if n > 0 {
			copyName := "the local copy"
			if onOrigin {
				copyName = "the copy on origin"
			}
			return fmt.Errorf("%s (%s) carries %d commit(s) of %s that %s does not have, so it was not created from %s; nothing was changed: recreate it from %s, or use another name",
				p.Branch, copyName, n, other, p.Base, p.Base, p.Base)
		}
	}
	return nil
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
		if cur, cerr := r.Current(); cerr != nil || cur != p.Branch {
			if err := refuseIfHeldElsewhere(r, p.Branch, "switch to it"); err != nil {
				return false, err
			}
		}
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

// changelogWritable refuses a CHANGELOG.md git does not track: rolling back
// removes a file HEAD does not have, and only the user has that one.
func changelogWritable(r gitops.Repo) error {
	root, err := r.Root()
	if err != nil {
		return err
	}
	if _, _, err := readChangelog(root); err != nil {
		return err // a symlink or an oversized file
	}
	switch _, err := os.Lstat(filepath.Join(root, changelogFile)); {
	case os.IsNotExist(err):
		return nil
	case err != nil:
		return err
	}
	tracked, err := (gitops.Repo{Dir: root}).Tracked(changelogFile)
	if err != nil {
		return err
	}
	if !tracked {
		return fmt.Errorf("%s is not tracked by git: commit it or move it away first", changelogFile)
	}
	return nil
}

// serviceSet is a service list as compared: neither order nor case means anything.
func serviceSet(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strings.ToLower(n)
	}
	slices.Sort(out)
	return out
}

// sameServices refuses to start a hotfix when main, which check and tag read,
// would treat it differently than develop, which start reads. Two lists of
// several services may differ (a service added on develop is not released
// yet) as long as main lists the service of the hotfix; any other difference,
// such as one repository with one service and the other with several, changes
// the labels and the version the hotfix needs.
func sameServices(client *ghapi.Client, develop config.Config, service string) error {
	data, _, err := client.File(".gh-mate", develop.Main)
	if err != nil {
		return err
	}
	main, err := config.Parse(data)
	if err != nil {
		return err
	}
	if len(develop.Services) > 1 && len(main.Services) > 1 {
		if slices.Contains(serviceSet(main.Services), strings.ToLower(service)) {
			return nil
		}
		return fmt.Errorf("the service %s is not listed in .gh-mate on %s; release it first or list it there before a hotfix", service, develop.Main)
	}
	if !slices.Equal(serviceSet(develop.Services), serviceSet(main.Services)) {
		return fmt.Errorf(".gh-mate must list the same services on %s and %s before a hotfix", develop.Main, model.Develop)
	}
	return nil
}

// commitChangelog adds the section of the version of p to the CHANGELOG.md at
// the root of the repository, commits it and pushes the branch. It is safe to
// repeat: a section already there is left as it is, added is false and kept is
// its body.
func commitChangelog(r gitops.Repo, p plan.Plan, prepare func(string) string, section func() (string, error)) (kept string, added bool, err error) {
	root, err := r.Root()
	if err != nil {
		return "", false, err
	}
	r = gitops.Repo{Dir: root}
	path, doc, err := readChangelog(root)
	if err != nil {
		return "", false, err
	}
	next := doc
	if prepare != nil {
		next = prepare(doc)
	}
	kept, there := changelog.Extract(next, p.Service, p.Version.String())
	if there && next == doc {
		return kept, false, nil
	}
	if err := changelogWritable(r); err != nil {
		return "", false, err
	}
	if !there {
		text, err := section()
		if err != nil {
			return "", false, err
		}
		next = changelog.Insert(next, text)
	}
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil { // #nosec G306 -- a repository file, readable like the rest of the tree
		return "", false, err
	}
	if err := r.CommitFile(changelogFile, "docs: changelog for "+p.Branch); err != nil {
		// Leave nothing behind: a staged file would make the rerun refuse a
		// dirty tree, and a written one would make it believe the job is done.
		if derr := r.Discard(changelogFile); derr != nil {
			return "", false, fmt.Errorf("%w (and the changelog could not be discarded: %v; run git restore --staged --worktree -- %s)", err, derr, changelogFile)
		}
		return "", false, err
	}
	return kept, !there, r.Push(p.Branch)
}

func today(d Deps) string { return d.Now().UTC().Format("2006-01-02") }

// writeHotfixChangelog adds the section of the next patch, listing the PR of the
// hotfix. Without a tag there is no version to write. A section left under a
// version that was tagged meanwhile no longer lists it.
func writeHotfixChangelog(notes io.Writer, d Deps, client *ghapi.Client, r gitops.Repo, p plan.Plan, number int) error {
	if p.PreviousTag == "" {
		who := p.Service
		if who == "" {
			who = "the repository"
		}
		fmt.Fprintf(notes, "note: %s has no tag yet, so %s gets no section for this hotfix\n", who, changelogFile)
		return nil
	}
	prefix := ""
	if p.Service != "" {
		prefix = p.Service + "/"
	}
	tags, err := client.Tags(prefix)
	if err != nil {
		return err
	}
	own := changelog.Entry{Number: number, Head: p.Branch}
	drop := func(doc string) string {
		versions := changelog.Listed(doc, p.Service, own)
		// Taken out only if it ends up listed: the section of the next version
		// may be another hotfix's, and is left as it is.
		if _, there := changelog.Extract(doc, p.Service, p.Version.String()); there && !slices.Contains(versions, p.Version.String()) {
			return doc
		}
		for _, v := range versions {
			if v != p.Version.String() && slices.Contains(tags, prefix+v) {
				doc = changelog.Drop(doc, p.Service, v, own)
			}
		}
		return doc
	}
	kept, added, err := commitChangelog(r, p, drop, func() (string, error) {
		return changelog.Section(p.Service, p.Version.String(), today(d), p.PreviousTag,
			[]changelog.Entry{own}), nil
	})
	if err == nil && !added && !strings.Contains(kept, fmt.Sprintf("(#%d)", number)) {
		fmt.Fprintf(notes, "note: %s already has a section for %s that does not list #%d; it was left as it is: is an earlier hotfix still untagged? If not, move the line of this PR by hand\n",
			changelogFile, p.Version, number)
	}
	return err
}

// writeChangelog adds the section of the release to CHANGELOG.md, with the PRs
// that are in the release branch and not in the latest tag. Each commit is
// resolved to its PR through the API; a commit that has none is counted and
// reported, never silently dropped. paths are the declared service folders.
func writeChangelog(notes io.Writer, d Deps, client *ghapi.Client, r gitops.Repo, p plan.Plan, paths map[string]string) error {
	_, _, err := commitChangelog(r, p, nil, func() (string, error) {
		return releaseSection(notes, d, client, r, p, paths)
	})
	return err
}

func releaseSection(notes io.Writer, d Deps, client *ghapi.Client, r gitops.Repo, p plan.Plan, paths map[string]string) (string, error) {
	if err := r.FetchTag(p.PreviousTag); err != nil {
		return "", err
	}
	commits, err := r.CommitsSince(p.PreviousTag, p.Branch, maxReleaseCommits)
	if err != nil {
		return "", err
	}
	prs, without, err := releasePulls(client, commits, p.Base, p.Service, paths)
	if err != nil {
		var files *pullFilesError
		if errors.As(err, &files) {
			return "", fmt.Errorf("%w; nothing was added to %s (a section you write and commit yourself is kept)", err, changelogFile)
		}
		return "", err
	}
	if without > 0 {
		fmt.Fprintf(notes, "note: %d commit(s) in this release have no pull request and are not in the changelog\n", without)
	}
	var entries []changelog.Entry
	for _, pr := range prs {
		entries = append(entries, changelog.Entry{Number: pr.Number, Head: pr.Head})
	}
	return changelog.Section(p.Service, p.Version.String(), today(d), p.PreviousTag, entries), nil
}

// pullFilesError is a failed read of the files of a PR, which the changelog
// explains in its own words.
type pullFilesError struct{ err error }

func (e *pullFilesError) Error() string { return e.err.Error() }
func (e *pullFilesError) Unwrap() error { return e.err }

// releasePulls finds the pull requests merged into base that the commits came
// from, each one once, in the order of the commits. It is the set a release
// lists in its changelog and the one its increment is decided from. In a
// monorepo only the PRs that concern the service stay. without counts the
// commits that came from no pull request.
func releasePulls(client *ghapi.Client, commits []string, base, service string, paths map[string]string) (prs []ghapi.PullRequest, without int, err error) {
	_, scoped := paths[service] // only then do the files of each PR matter
	seen := map[int]bool{}
	for _, sha := range commits {
		found, err := client.PullsOfCommit(sha)
		if err != nil {
			return nil, 0, err
		}
		has := false
		for _, pr := range found {
			if !pr.Merged || pr.Base != base || strings.HasPrefix(pr.Head, "automated/") {
				continue
			}
			has = true
			if seen[pr.Number] {
				continue
			}
			seen[pr.Number] = true
			if scoped {
				files, err := client.PullFiles(pr.Number)
				if err != nil {
					return nil, 0, &pullFilesError{err}
				}
				if !changelog.Concerns(paths, service, files) {
					continue
				}
			}
			prs = append(prs, pr)
		}
		if !has && len(found) == 0 {
			without++
		}
	}
	return prs, without, nil
}

// decideRelease is the increment of a release that was asked for with auto: the
// highest decision of the pull requests merged into base since the previous tag,
// the ones the changelog will list. It reads origin's base, never a local copy.
// With nothing that moves the version it fails and nothing is created.
func decideRelease(client *ghapi.Client, r gitops.Repo, cfg config.Config, service, previousTag, base string) (plan.Decision, error) {
	if err := r.Fetch(base); err != nil {
		return plan.Decision{}, err
	}
	if err := r.FetchTag(previousTag); err != nil {
		return plan.Decision{}, err
	}
	commits, err := r.CommitsSinceOrigin(previousTag, base, maxReleaseCommits)
	if err != nil {
		return plan.Decision{}, err
	}
	prs, _, err := releasePulls(client, commits, base, service, cfg.Paths)
	if err != nil {
		return plan.Decision{}, err
	}
	in := make([]bump.PR, len(prs))
	for i, pr := range prs {
		in[i] = bump.PR{Head: pr.Head, Labels: pr.Labels}
	}
	got := bump.Decide(in)
	if got.Level == bump.None {
		why := fmt.Sprintf("no pull request was merged into %s", base)
		if len(prs) > 0 {
			why = fmt.Sprintf("none of the %d pull request(s) merged into %s moves the version", len(prs), base)
		}
		return plan.Decision{}, fmt.Errorf("nothing to release: %s since %s; nothing was created (type major, minor or patch to make a release anyway)", why, previousTag)
	}
	noun := "PRs"
	if got.PRs == 1 {
		noun = "PR"
	}
	return plan.Decision{
		Increment: got.Level.Increment(),
		Reason: fmt.Sprintf("auto: %s (%d %s since %s: %d major, %d minor, %d patch, %d none)",
			got.Level, got.PRs, noun, previousTag, got.Counts[bump.Major], got.Counts[bump.Minor], got.Counts[bump.Patch], got.Counts[bump.None]),
	}, nil
}

// versionText is the version a release or a hotfix is going to make, "" for the
// other kinds.
func versionText(p plan.Plan) string {
	if v := p.Version; v.Major == 0 && v.Minor == 0 && v.Patch == 0 {
		return ""
	}
	return p.Version.String()
}
