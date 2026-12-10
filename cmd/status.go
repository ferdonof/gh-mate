package cmd

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/account"
	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/finish"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
	"gh-mate/internal/release"
)

func newStatus(d Deps) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "status [--json]",
		Short: "Show where the current branch stands in the Gitflow lifecycle",
		Long: "Shows, for the current branch: its type, base and target (develop and support branches have none); its pull request (draft or ready, and the URL); " +
			"the checks, the checks the target branch requires that are missing or have not passed, and the review decision; the commits it is ahead of and behind origin/<target>; " +
			"and a warning if the PR is a merged release/* or hotfix/* whose tag does not exist yet.\n\n" +
			"It only reads: nothing is written or changed.\n\n" +
			"With --json it prints the same facts as one JSON document on stdout, for scripts, CI and agents: " +
			"the keys are schema (1), branch, pull_request, checks, review, position, tag and warnings; a part that is unknown is null, never missing. " +
			"If anything cannot be read it prints nothing on stdout and fails, so a half document never passes for a whole one. Notes go to stderr.",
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
			report, err := collectStatus(client, d.Dir, branch, parsed)
			if asJSON {
				// Nothing on stdout when a read failed: half a document is worse than none.
				if err != nil {
					return err
				}
				return renderStatusJSON(c.OutOrStdout(), c.ErrOrStderr(), report)
			}
			renderStatusText(c.OutOrStdout(), c.ErrOrStderr(), report)
			return err
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the status as one JSON document, for scripts, CI and agents")
	return c
}

// statusReport is everything status knows, collected before any of it is shown,
// so the text and the JSON are two views of the same facts. A part that could not
// be read is nil or empty; the error of the read comes back next to the report,
// which then holds what was read before it.
type statusReport struct {
	Branch        string
	Kind          string
	Base          string // "" when CI creates the branch
	Target        string
	NoPullRequest bool
	PR            *statusPR
	Warnings      []string // without the "Warning: " prefix of the text
	Tag           *statusTag
	ChecksUnknown bool
	Checks        *statusChecks
	Review        *statusReview
	Position      *statusPosition
	Notes         []string // for stderr
}

type statusPR struct {
	Number int
	State  string // draft, ready or merged
	URL    string
	Base   string
}

type statusTag struct {
	Name   string
	Exists bool
}

type statusCheck struct{ Name, State string }

type statusChecks struct {
	Passed, Failed, Running int
	Items                   []statusCheck
	Missing                 []string
}

type statusReview struct {
	Approvals int
	ChangedBy []string
}

type statusPosition struct{ Ahead, Behind int }

// collectStatus reads the pull request, its checks and review and the position
// of the branch. It keeps going after a failed read of the API, as status always
// did: the position is local and is shown anyway.
func collectStatus(client *ghapi.Client, dir, branch string, parsed model.Parsed) (statusReport, error) {
	def := parsed.Def
	report := statusReport{Branch: branch, Kind: string(parsed.Kind), Base: def.Base, Target: def.Target}
	// A shared branch merges into nothing, so there is no position to compare.
	position := func(target string) {
		if target != "" {
			report.Position, report.Notes = positionOf(dir, branch, target)
		}
	}

	pr, err := client.PullRequestForBranch(branch)
	merged := false
	if errors.Is(err, ghapi.ErrNoPullRequest) {
		pr, err = client.MergedPullRequestForBranch(branch)
		merged = err == nil
		if errors.Is(err, ghapi.ErrNoPullRequest) {
			report.NoPullRequest = true
			position(def.Target)
			return report, nil
		}
	}
	if err != nil {
		return report, err
	}

	state := "ready"
	switch {
	case merged:
		state = "merged"
	case pr.Draft:
		state = "draft"
	}
	report.PR = &statusPR{Number: pr.Number, State: state, URL: pr.URL, Base: pr.Base}
	// A hotfix for a support line is cut from it and goes into it.
	target, onLine := def.Target, parsed.Kind == "hotfix" && onSupportLine(client, pr)
	if onLine {
		report.Base, report.Target, target = pr.Base, pr.Base, pr.Base
	}

	if merged {
		if parsed.Kind == "release" || parsed.Kind == "hotfix" {
			tagOf(&report, client, pr)
		}
		position(target)
		return report, nil
	}
	want := expectedTarget(client, pr, def.Target)
	if onLine {
		want = pr.Base
	}
	if want != "" && pr.Base != want {
		report.Warnings = append(report.Warnings,
			fmt.Sprintf("PR #%d goes into %q, but a %s branch goes into %s; see gh mate check", pr.Number, Sanitize(pr.Base), parsed.Kind, want))
	}
	err = checksAndReviewOf(&report, client, pr)
	// The position is local: it is there even if the API calls failed.
	position(target)
	return report, err
}

// renderStatusText shows the report the way status always has.
func renderStatusText(out, warn io.Writer, r statusReport) {
	if r.Target == "" {
		fmt.Fprintf(out, "Branch %s (%s): a shared branch, with no base or target of its own\n", Sanitize(r.Branch), r.Kind)
	} else {
		fmt.Fprintf(out, "Branch %s (%s): from %s, into %s\n", Sanitize(r.Branch), r.Kind, orNone(r.Base), r.Target)
	}
	if r.NoPullRequest {
		fmt.Fprintln(out, "There is no open or merged pull request for this branch")
	} else if r.PR != nil {
		switch r.PR.State {
		case "merged":
			fmt.Fprintf(out, "PR #%d: merged into %s: %s\n", r.PR.Number, r.PR.Base, Sanitize(r.PR.URL))
		case "draft":
			fmt.Fprintf(out, "PR #%d: draft: %s\n", r.PR.Number, Sanitize(r.PR.URL))
		default:
			fmt.Fprintf(out, "PR #%d: ready for review: %s\n", r.PR.Number, Sanitize(r.PR.URL))
		}
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(out, "Warning: %s\n", w)
	}
	if r.Tag != nil && r.Tag.Exists {
		fmt.Fprintf(out, "Tag %s is on the merge commit\n", r.Tag.Name)
	}
	if r.ChecksUnknown {
		fmt.Fprintln(out, "Checks: unknown (the head commit is not readable)")
	}
	if c := r.Checks; c != nil {
		fmt.Fprintf(out, "Checks: %s\n", countsText(c.Passed, c.Failed, c.Running))
		for _, it := range c.Items {
			fmt.Fprintf(out, "  %s: %s\n", Sanitize(it.Name), it.State)
		}
		for _, line := range c.Missing {
			fmt.Fprintf(out, "  %s\n", line)
		}
	}
	if rv := r.Review; rv != nil {
		for _, line := range reviewText(rv.Approvals, rv.ChangedBy) {
			fmt.Fprintf(out, "Review: %s\n", line)
		}
	}
	if p := r.Position; p != nil {
		fmt.Fprintf(out, "Commits: %d ahead, %d behind origin/%s\n", p.Ahead, p.Behind, r.Target)
	}
	for _, n := range r.Notes {
		fmt.Fprintln(warn, n)
	}
}

// onSupportLine says whether the PR goes into a support line of this repository.
// The services come from the configuration of that very branch; a configuration
// that cannot be read says no, so nothing is excused.
func onSupportLine(client *ghapi.Client, pr ghapi.PullRequest) bool {
	if !strings.HasPrefix(pr.Base, "support/") {
		return false
	}
	data, _, err := client.File(".gh-mate", pr.Base)
	if err != nil {
		return false
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return false
	}
	_, ok := check.SupportTarget(pr.Base, cfg.Services)
	return ok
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

// checksAndReviewOf reads the checks, the required checks that are not met and
// the review. An unreadable rule fails the call after the rest was read.
func checksAndReviewOf(r *statusReport, client *ghapi.Client, pr ghapi.PullRequest) error {
	var rulesErr error
	if pr.HeadSHA == "" {
		r.ChecksUnknown = true
	} else {
		checks, err := client.Checks(pr.HeadSHA)
		if err != nil {
			return err
		}
		c := &statusChecks{Items: []statusCheck{}, Missing: []string{}}
		c.Passed, c.Failed, c.Running = tally(checks)
		for _, ch := range checks {
			c.Items = append(c.Items, statusCheck{Name: ch.Name, State: checkState(ch)})
		}
		r.Checks = c
		var required []finish.Required
		required, rulesErr = requiredChecks(client, pr.Base)
		if rulesErr == nil {
			var attributed []ghapi.Check
			if attributed, rulesErr = attribute(client, pr.HeadSHA, required, checks); rulesErr == nil {
				c.Missing = append(c.Missing, finish.Unmet(required, gateChecks(attributed))...)
			}
		}
	}
	approvals, changedBy, err := reviewOf(client, pr)
	if err != nil {
		return err
	}
	r.Review = &statusReview{Approvals: approvals, ChangedBy: changedBy}
	return rulesErr
}

// countChecks summarizes the checks of a commit.
func countChecks(checks []ghapi.Check) string {
	passed, failed, running := tally(checks)
	return countsText(passed, failed, running)
}

func tally(checks []ghapi.Check) (passed, failed, running int) {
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
	return passed, failed, running
}

func countsText(passed, failed, running int) string {
	if passed+failed+running == 0 {
		return "none"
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

// reviewOf is the review decision of a PR: who asked for changes, and how many
// approved its head commit.
func reviewOf(client *ghapi.Client, pr ghapi.PullRequest) (approvals int, changedBy []string, err error) {
	reviews, err := client.Reviews(pr.Number)
	if err != nil {
		return 0, nil, err
	}
	var rs []finish.Review
	for _, r := range reviews {
		rs = append(rs, finish.Review{User: r.User, State: r.State, Commit: r.Commit, Association: r.Association})
	}
	approvals, changedBy = finish.Reviewed(rs, pr.HeadSHA)
	return approvals, changedBy, nil
}

// reviewLines is the review decision of a PR, one line each.
func reviewLines(client *ghapi.Client, pr ghapi.PullRequest) ([]string, error) {
	approvals, changedBy, err := reviewOf(client, pr)
	if err != nil {
		return nil, err
	}
	return reviewText(approvals, changedBy), nil
}

func reviewText(approvals int, changedBy []string) []string {
	switch {
	case len(changedBy) > 0:
		var lines []string
		for _, u := range changedBy {
			lines = append(lines, fmt.Sprintf("changes requested by %q", u))
		}
		return lines
	case approvals > 0:
		return []string{fmt.Sprintf("approved by %d", approvals)}
	}
	return []string{"none yet"}
}

// positionOf says how far the branch is from its target. A failed fetch is only
// a note: the rest of the status does not depend on it.
func positionOf(dir, branch, target string) (*statusPosition, []string) {
	r := gitops.Repo{Dir: dir}
	if err := r.Fetch(target); err != nil {
		return nil, []string{fmt.Sprintf("note: could not fetch %s, so the position is unknown: %s", target, SanitizeError(err.Error()))}
	}
	ahead, behind, err := r.AheadBehind(branch, target)
	if err != nil {
		return nil, []string{fmt.Sprintf("note: could not compare with %s: %s", target, SanitizeError(err.Error()))}
	}
	return &statusPosition{Ahead: ahead, Behind: behind}, nil
}

// tagOf records whether a merged release or hotfix has its tag on the merge
// commit, and warns while it has not.
func tagOf(r *statusReport, client *ghapi.Client, pr ghapi.PullRequest) {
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
		r.Warnings = append(r.Warnings, "cannot tell whether the tag exists: "+SanitizeError(err.Error()))
	case res.AlreadyTagged:
		r.Tag = &statusTag{Name: res.Tag, Exists: true}
	default:
		r.Tag = &statusTag{Name: res.Tag}
		r.Warnings = append(r.Warnings, fmt.Sprintf("the tag %s does not exist yet; run: gh mate tag --pr %d", res.Tag, pr.Number))
	}
}
