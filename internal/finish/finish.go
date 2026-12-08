// Package finish holds the rules that decide whether a PR may be merged by
// gh mate finish. It is pure: the caller reads the PR, its checks and its
// reviews from the API and passes them in.
package finish

import "fmt"

// Check is one check run or commit status of the PR's head commit.
type Check struct {
	Name       string
	Done       bool   // the check finished
	Conclusion string // only meaningful when Done
}

// Review is one review of the PR, in the order GitHub lists them (oldest first).
type Review struct {
	User, State string
	Commit      string // the commit that was reviewed
	Association string // what the author is to the repository, as GitHub says it
}

// Input is everything the gate looks at.
type Input struct {
	Draft   bool
	Head    string // the commit that would be merged
	Checks  []Check
	Reviews []Review
	// Unreviewed allows a merge with no approving review, for repositories
	// that do not require one. It never overrides a requested change.
	Unreviewed bool
	// NoChecks allows a merge when the commit has no check at all, for
	// repositories without CI. It never overrides a check that exists.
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
	for _, c := range in.Checks {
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
