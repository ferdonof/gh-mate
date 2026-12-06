// Package finish holds the rules that decide whether a PR may be merged by
// gh flow finish. It is pure: the caller reads the PR, its checks and its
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
type Review struct{ User, State string }

// Input is everything the gate looks at.
type Input struct {
	Draft   bool
	Checks  []Check
	Reviews []Review
	// Unreviewed allows a merge with no approving review, for repositories
	// that do not require one. It never overrides a requested change.
	Unreviewed bool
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
	for _, c := range in.Checks {
		switch {
		case !c.Done:
			missing = append(missing, fmt.Sprintf("check %q is not finished", c.Name))
		case !passing(c.Conclusion):
			missing = append(missing, fmt.Sprintf("check %q did not pass (%q)", c.Name, c.Conclusion))
		}
	}

	// The latest meaningful review of each person counts. A comment changes
	// nothing; a dismissal takes the earlier verdict back.
	latest := map[string]string{}
	var order []string
	for _, r := range in.Reviews {
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			if _, seen := latest[r.User]; !seen {
				order = append(order, r.User)
			}
			latest[r.User] = r.State
		}
	}
	approvals := 0
	for _, u := range order {
		switch latest[u] {
		case "APPROVED":
			approvals++
		case "CHANGES_REQUESTED":
			missing = append(missing, fmt.Sprintf("%q requested changes", u))
		}
	}
	if approvals == 0 && !in.Unreviewed && !hasChangesRequested(latest) {
		missing = append(missing, "no approving review; get one, or pass --unreviewed if this repository does not require it")
	}
	return missing
}

func hasChangesRequested(latest map[string]string) bool {
	for _, s := range latest {
		if s == "CHANGES_REQUESTED" {
			return true
		}
	}
	return false
}

func passing(conclusion string) bool {
	return conclusion == "success" || conclusion == "neutral" || conclusion == "skipped"
}
