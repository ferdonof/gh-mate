package cmd

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/plan"
)

const (
	dryRunFlag = "dry-run"
	dryRunDone = "Dry run: nothing was changed"
)

var errDryRun = errors.New("dry run: gh mate tried to write to GitHub and was stopped; this is a bug, please report it")

func addDryRun(c *cobra.Command, dry *bool) {
	c.Flags().BoolVar(dry, dryRunFlag, false, "show what would be done and change nothing (it may git fetch)")
}

func isDryRun(c *cobra.Command) bool {
	dry, err := c.Flags().GetBool(dryRunFlag)
	return err == nil && dry // commands without the flag are not dry runs
}

// readOnlyREST is what a dry run gets in place of the API client, so that a
// write some command forgot to skip cannot reach GitHub. It does not embed the
// client: a method added to the interface must be decided here.
type readOnlyREST struct{ rest ghapi.REST }

func (r readOnlyREST) Get(path string, response interface{}) error {
	return r.rest.Get(path, response)
}
func (readOnlyREST) Post(string, io.Reader, interface{}) error  { return errDryRun }
func (readOnlyREST) Put(string, io.Reader, interface{}) error   { return errDryRun }
func (readOnlyREST) Patch(string, io.Reader, interface{}) error { return errDryRun }

// readOnlyGraphQL refuses everything: gh mate only uses GraphQL to write.
type readOnlyGraphQL struct{}

func (readOnlyGraphQL) Do(string, map[string]interface{}, interface{}) error { return errDryRun }

// describeStart says what start would do, after the same checks.
func describeStart(out io.Writer, r gitops.Repo, p plan.Plan, open ghapi.PullRequest, branchOnly bool) error {
	if err := r.Clean(); err != nil {
		return err
	}
	if err := r.Fetch(p.Base); err != nil {
		return err
	}
	local, err := r.LocalExists(p.Branch)
	if err != nil {
		return err
	}
	remote, err := r.RemoteExists(p.Branch)
	if err != nil {
		return err
	}
	empty := false // whether start would have to add the empty commit
	switch {
	case local:
		cur, err := r.Current()
		if err != nil {
			return err
		}
		if cur != p.Branch {
			if err := refuseIfHeldElsewhere(r, p.Branch, "switch to it"); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "Would switch to the local branch %s\n", p.Branch)
		ahead, err := r.Ahead(p.Branch, p.Base)
		if err != nil {
			return err
		}
		empty = ahead == 0
	case remote:
		fmt.Fprintf(out, "Would check out origin's branch %s\n", p.Branch)
		if err := r.Fetch(p.Branch); err != nil {
			return err
		}
		tip, err := r.RemoteTip(p.Branch)
		if err != nil {
			return err
		}
		base, err := r.RemoteTip(p.Base)
		if err != nil {
			return err
		}
		if empty, err = r.IsAncestor(tip, base); err != nil {
			return err
		}
	default:
		fmt.Fprintf(out, "Would create the branch %s from %s\n", p.Branch, p.Base)
		empty = true
	}
	if !branchOnly {
		if empty {
			fmt.Fprintln(out, "Would add an empty commit, so GitHub accepts the PR")
		}
		fmt.Fprintf(out, "Would push %s to origin\n", p.Branch)
		if p.Def.Kind == "release" {
			fmt.Fprintf(out, "Would add %s to %s, commit and push it, unless it is already there\n", p.Version, changelogFile)
		}
		if open.Number == 0 {
			fmt.Fprintf(out, "Would open a draft PR into %s titled %q\n", p.Target, p.Title)
		} else {
			fmt.Fprintf(out, "PR #%d is already open; it would be reused\n", open.Number)
		}
		for _, l := range p.Labels() {
			fmt.Fprintf(out, "Would add the label %s\n", l)
		}
		if p.Def.Kind == "hotfix" {
			if p.PreviousTag == "" {
				fmt.Fprintf(out, "Would add no section to %s: there is no tag yet\n", changelogFile)
			} else {
				what := p.Version.String()
				if p.Service != "" {
					what = p.Service + " " + what
				}
				fmt.Fprintf(out, "Would add %s to %s, listing the PR, commit and push it, unless it is already there\n", what, changelogFile)
			}
		}
	}
	fmt.Fprintln(out, dryRunDone)
	return nil
}

// describeFinish says what finish would do with a PR that passed the gate.
func describeFinish(out io.Writer, dir string, pr ghapi.PullRequest, method, landing string, tags bool, impact string) error {
	fmt.Fprintf(out, "PR #%d is ready to finish\n", pr.Number)
	if impact != "" {
		fmt.Fprintln(out, impact)
	}
	fmt.Fprintf(out, "Would merge PR #%d into %s (%s)\n", pr.Number, pr.Base, method)
	fmt.Fprintf(out, "Would delete the remote branch %s\n", pr.Head)
	if tags {
		fmt.Fprintln(out, "Would tag the merge commit, publish the GitHub Release and open the sync PR")
	}
	r := gitops.Repo{Dir: dir}
	exists, err := r.LocalExists(pr.Head)
	if err != nil {
		return err
	}
	if exists {
		tip, err := r.Tip(pr.Head)
		if err != nil {
			return err
		}
		cur, err := r.Current()
		if err != nil {
			return err
		}
		if cur == pr.Head {
			if r.Clean() != nil {
				fmt.Fprintf(out, "Would leave the clone on %s: it has uncommitted changes\n", pr.Head)
				fmt.Fprintln(out, dryRunDone)
				return nil
			}
			if held, err := heldNote(r, landing); err != nil {
				return err
			} else if held != "" {
				fmt.Fprintf(out, "Would leave the clone on %s: %s is %s\n", pr.Head, landing, held)
				fmt.Fprintln(out, dryRunDone)
				return nil
			}
			fmt.Fprintf(out, "Would switch the clone to %s and update it\n", landing)
		} else if held, err := heldNote(r, pr.Head); err != nil {
			return err
		} else if held != "" {
			fmt.Fprintf(out, "Would keep the local branch %s: it is %s\n", pr.Head, held)
			fmt.Fprintln(out, dryRunDone)
			return nil
		}
		if tip == pr.HeadSHA {
			fmt.Fprintf(out, "Would delete the local branch %s\n", pr.Head)
		} else {
			fmt.Fprintf(out, "Would keep the local branch %s: it has commits that would not be merged\n", pr.Head)
		}
	}
	fmt.Fprintln(out, dryRunDone)
	return nil
}
