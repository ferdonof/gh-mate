// Package bump decides how much a pull request moves the version of the next
// release. The decision is made when the PR is merged and kept as a label on it;
// a release then takes the highest of the PRs it contains.
package bump

import "strings"

// Level is how much a change moves the version. The order matters: a higher
// level wins.
type Level int

const (
	None Level = iota // the change does not move the version
	Patch
	Minor
	Major
)

// LabelPrefix starts the label that records a decision: bump/minor.
const LabelPrefix = "bump/"

var names = [...]string{None: "none", Patch: "patch", Minor: "minor", Major: "major"}

func (l Level) String() string {
	if l < None || l > Major {
		return "unknown"
	}
	return names[l]
}

// Increment is the argument of gh mate start release for the level; "" for None,
// which does not make a release by itself.
func (l Level) Increment() string {
	if l == None {
		return ""
	}
	return l.String()
}

// Label is the label that records the level on a PR.
func Label(l Level) string { return LabelPrefix + l.String() }

// Parse reads one of the four names, spelled exactly.
func Parse(name string) (Level, bool) {
	for l := None; l <= Major; l++ {
		if names[l] == name {
			return l, true
		}
	}
	return None, false
}

// Default is what a branch of this head moves when nobody said otherwise: a
// feature is minor, a bugfix or a hotfix is patch and a chore moves nothing. A
// head outside the model is still code, so it counts as patch.
func Default(head string) Level {
	kind, _, found := strings.Cut(head, "/")
	if !found {
		return Patch
	}
	switch kind {
	case "feature":
		return Minor
	case "chore":
		return None
	}
	return Patch // bugfix, hotfix and what the model does not know
}

// Explicit is the decision the labels of a PR carry, if they carry one. The
// labels come from outside, so only the four exact spellings count; any other
// label is not a decision and is ignored. Of several, the highest wins.
func Explicit(labels []string) (Level, bool) {
	found, level := false, None
	for _, label := range labels {
		name, ok := strings.CutPrefix(label, LabelPrefix)
		if !ok {
			continue
		}
		l, ok := Parse(name)
		if !ok {
			continue
		}
		if !found || l > level {
			found, level = true, l
		}
	}
	return level, found
}

// Of is the decision of a PR: its labels, or else the default of its branch.
func Of(labels []string, head string) Level {
	if level, ok := Explicit(labels); ok {
		return level
	}
	return Default(head)
}

// PR is what a decision needs of a pull request.
type PR struct {
	Head   string
	Labels []string
}

// Result is the decision of a release.
type Result struct {
	Level  Level
	PRs    int
	Counts [Major + 1]int // how many PRs decided each level
}

// Decide takes the highest decision among the PRs. With none, or when every one
// is None, the level is None: there is nothing to release.
func Decide(prs []PR) Result {
	r := Result{PRs: len(prs)}
	for _, pr := range prs {
		l := Of(pr.Labels, pr.Head)
		r.Counts[l]++
		if l > r.Level {
			r.Level = l
		}
	}
	return r
}
