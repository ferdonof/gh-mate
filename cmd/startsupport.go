package cmd

import (
	"fmt"
	"io"

	"gh-mate/internal/gitops"
	"gh-mate/internal/plan"
)

// startSupport publishes support/<line> on origin at the commit of the latest tag
// of the line. It never touches the clone: no switch, no local branch, no commit,
// and no PR, because a support branch is long-lived like develop. A branch that
// exists is kept, and must already hold that tag: it is the line, not a copy of
// something else. It says whether the branch existed.
func startSupport(out io.Writer, r gitops.Repo, p plan.Plan, dry bool) (existed bool, err error) {
	sha, err := r.TagCommit(p.PreviousTag)
	if err != nil {
		return false, err
	}
	if existed, err = r.RemoteExists(p.Branch); err != nil {
		return false, err
	}
	if existed {
		if err := r.Fetch(p.Branch); err != nil {
			return true, fmt.Errorf("cannot read origin's %s: %w", p.Branch, err)
		}
		tip, err := r.RemoteTip(p.Branch)
		if err != nil {
			return true, err
		}
		holds, err := r.IsAncestor(sha, tip)
		if err != nil {
			return true, err
		}
		if !holds {
			return true, fmt.Errorf("origin's %s does not contain the tag %s, so it is not the line of that tag; look at it, nothing was changed", p.Branch, p.PreviousTag)
		}
	}
	next := fmt.Sprintf("Next: fix it with: gh mate start hotfix --on %s <name in words>", p.Branch)
	switch {
	case existed:
		fmt.Fprintf(out, "Branch %s already exists on origin and holds the tag %s\n", p.Branch, p.PreviousTag)
		if dry {
			fmt.Fprintln(out, dryRunDone)
			return true, nil
		}
		fmt.Fprintln(out, next)
	case dry:
		fmt.Fprintf(out, "Would create the branch %s on origin from the tag %s (%s)\n%s\n", p.Branch, p.PreviousTag, sha[:12], dryRunDone)
	default:
		if err := r.CreateRemoteAt(p.Branch, sha); err != nil {
			return false, err
		}
		fmt.Fprintf(out, "Branch %s created on origin from the tag %s (%s)\n%s\n", p.Branch, p.PreviousTag, sha[:12], next)
	}
	return existed, nil
}
