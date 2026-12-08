// Package finish holds the rules that decide whether a PR may be merged by
// gh mate finish. It is pure: the caller reads the PR, its checks and its
// reviews from the API and passes them in.
package finish

import (
	"fmt"
	"slices"
)

// Check is one check run or commit status of the PR's head commit.
type Check struct {
	Name       string
	Done       bool   // the check finished
	Conclusion string // only meaningful when Done
	App        int64  // the GitHub App of a check run; 0 when it is not known
	Status     bool   // a commit status, which carries no App
}

// Required is a check the target branch asks for.
type Required struct {
	Name string
	App  int64 // the GitHub App that must report it; 0 for any
}

// Review is one review of the PR, in the order GitHub lists them (oldest first).
type Review struct {
	User, State string
	Commit      string // the commit that was reviewed
	Association string // what the author is to the repository, as GitHub says it
}

// Input is everything the gate looks at.
type Input struct {
	Draft  bool
	Head   string // the commit that would be merged
	Checks []Check
	// Required are the checks of the target branch's rules; no flag skips them.
	Required []Required
	Reviews  []Review
	// Unreviewed allows a merge with no approving review, for repositories
	// that do not require one. It never overrides a requested change.
	Unreviewed bool
	// NoChecks allows a merge when the commit has no check at all, for
	// repositories without CI. It never overrides a check that exists or one
	// that is required.
	NoChecks bool
	// Conflicts is the target branch the PR conflicts with, "" if none is known.
	Conflicts string
}

// Gate returns what stands between the PR and the merge; empty means it may
// go. Anything it does not recognize counts as not passing: it fails closed.
// Names are quoted with %q so a hostile check name cannot carry escape
// sequences to the terminal.
func Gate(in Input) []string {
	var missing []string
	if in.Draft {
		missing = append(missing, "the PR is a draft; mark it ready for review first")
	}
	if in.Conflicts != "" {
		missing = append(missing, fmt.Sprintf("the PR has conflicts with %q; run gh mate update on its branch, solve them and push", in.Conflicts))
	}
	// CI that has not registered its checks yet looks the same as no CI. With
	// conflicts GitHub does not run it, so there is nothing to wait for.
	if len(in.Checks) == 0 && !in.NoChecks && in.Conflicts == "" {
		missing = append(missing, "no check ran on the head commit; wait for CI to start, or pass --no-checks if this repository has none")
	}
	missing = append(missing, Unmet(in.Required, in.Checks)...)
	for _, c := range in.Checks {
		// A required check is already named above.
		if slices.ContainsFunc(in.Required, func(r Required) bool { return r.metBy(c) }) {
			continue
		}
		switch {
		case !c.Done:
			missing = append(missing, fmt.Sprintf("check %q is not finished", c.Name))
		case !passing(c.Conclusion):
			missing = append(missing, fmt.Sprintf("check %q did not pass (%q)", c.Name, c.Conclusion))
		}
	}

	approvals, changes := Reviewed(in.Reviews, in.Head)
	for _, u := range changes {
		missing = append(missing, fmt.Sprintf("%q requested changes", u))
	}
	if approvals == 0 && !in.Unreviewed && len(changes) == 0 {
		missing = append(missing, "no approving review of the head commit by an owner, member or collaborator; get one, or pass --unreviewed if this repository does not require it")
	}
	return missing
}

// metBy reports whether c is a report of this requirement, passed or not.
func (r Required) metBy(c Check) bool {
	return c.Name == r.Name && (r.App == 0 || c.App == r.App)
}

// Unmet says which required checks are missing or did not pass, one line for
// each. Every report of a required check must have passed. When an App is
// required, only a report attributed to that App counts: a check run says its
// App, and a commit status only when its poster could be identified.
func Unmet(required []Required, checks []Check) []string {
	var out []string
	for _, r := range required {
		found, status, problem := false, false, ""
		for _, c := range checks {
			status = status || (c.Status && c.Name == r.Name)
			if !r.metBy(c) {
				continue
			}
			found = true
			switch {
			case c.Done && !passing(c.Conclusion):
				problem = fmt.Sprintf("did not pass (%q)", c.Conclusion)
			case !c.Done && problem == "":
				problem = "is not finished"
			}
		}
		switch {
		case !found && r.App != 0 && status:
			out = append(out, fmt.Sprintf("required check %q must come from app %d, and the commit status that reports it was not posted by that app", r.Name, r.App))
		case !found && r.App != 0:
			out = append(out, fmt.Sprintf("required check %q (from app %d) is missing on the head commit", r.Name, r.App))
		case !found:
			out = append(out, fmt.Sprintf("required check %q is missing on the head commit", r.Name))
		case problem != "":
			out = append(out, fmt.Sprintf("required check %q %s", r.Name, problem))
		}
	}
	return out
}

// Reviewed counts the approvals of head and lists who still has changes
// requested. The latest meaningful review of each person counts: a comment
// changes nothing and a dismissal takes the earlier verdict back.
//
// An approval counts only for the commit that was read, and only from an owner,
// member or collaborator: on a public repository anyone can submit one. A
// requested change blocks whoever asked and whenever.
func Reviewed(reviews []Review, head string) (approvals int, changesBy []string) {
	latest := map[string]Review{}
	var order []string
	for _, r := range reviews {
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			if _, seen := latest[r.User]; !seen {
				order = append(order, r.User)
			}
			latest[r.User] = r
		}
	}
	for _, u := range order {
		r := latest[u]
		switch r.State {
		case "APPROVED":
			if head != "" && r.Commit == head && trusted(r.Association) {
				approvals++
			}
		case "CHANGES_REQUESTED":
			changesBy = append(changesBy, u)
		}
	}
	return approvals, changesBy
}

func trusted(association string) bool {
	return association == "OWNER" || association == "MEMBER" || association == "COLLABORATOR"
}

func passing(conclusion string) bool {
	return conclusion == "success" || conclusion == "neutral" || conclusion == "skipped"
}
