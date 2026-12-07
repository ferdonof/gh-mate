package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	closePath = "repos/acme/gh-flow/pulls/7"
)

func abortEnv(t *testing.T) (*startEnv, string) {
	t.Helper()
	e := newStartEnv(t)
	tip := e.workBranch(t, featBranch, "develop")
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.pages[cfgDevelop] = "HTTP 404"
	e.patchPages = map[string]string{closePath: `{"state":"closed"}`}
	return e, tip
}

func localBranches(t *testing.T, dir string) string {
	t.Helper()
	return gitIn(t, dir, "for-each-ref", "--format=%(refname:short)", "refs/heads")
}

func untouched(t *testing.T, e *startEnv) {
	t.Helper()
	gitIn(t, e.bare, "rev-parse", "--verify", "refs/heads/"+featBranch)
	if len(e.patches)+len(e.dels) != 0 || !strings.Contains(localBranches(t, e.dir), featBranch) {
		t.Errorf("nothing may be changed: patches=%v dels=%v branches=%q", e.patches, e.dels, localBranches(t, e.dir))
	}
}

func TestAbortClosesThePRDeletesBothBranchesAndReturnsToTheBase(t *testing.T) {
	e, _ := abortEnv(t)
	if err := e.run(true, "y\n", "abort"); err != nil {
		t.Fatal(err)
	}
	if len(e.patches) != 1 || e.patches[0] != closePath+` {"state":"closed"}` {
		t.Errorf("patches = %v", e.patches)
	}
	if got := gitIn(t, e.bare, "for-each-ref", "refs/heads/"+featBranch); got != "" {
		t.Errorf("the remote branch must be deleted: %q", got)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "develop" {
		t.Errorf("on %q", got)
	}
	if strings.Contains(localBranches(t, e.dir), featBranch) {
		t.Error("the local branch must be deleted")
	}
}

func TestAbortAsksFirstAndSaysWhatWouldBeLost(t *testing.T) {
	e, _ := abortEnv(t)
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "not pushed")
	for _, answer := range []string{"n\n", "\n", ""} {
		if err := e.run(true, answer, "abort"); err == nil {
			t.Errorf("answer %q must not abort", answer)
		}
		untouched(t, e)
	}
	if !strings.Contains(e.out.String(), "1 commit(s) that were never pushed") {
		t.Errorf("out = %q", e.out)
	}
	if err := e.run(false, "", "abort"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal: %v", err)
	}
	untouched(t, e)
	if err := e.run(false, "", "abort", "--yes"); err != nil {
		t.Fatal(err)
	}
}

func TestAbortRefusesToLoseOtherPeoplesCommitsEvenWithYes(t *testing.T) {
	e, _ := abortEnv(t)
	e.serverCommit(t, featBranch, "extra.txt", "x")
	if err := e.run(false, "", "abort", "--yes"); err == nil || !strings.Contains(err.Error(), "commits") {
		t.Fatalf("err = %v", err)
	}
	untouched(t, e)
}

func TestAbortRefusesAMergedPRADirtyTreeAndASharedBranch(t *testing.T) {
	e, _ := abortEnv(t)
	e.pages[e.prList(featBranch)] = "[]"
	e.pages[e.allPRs(featBranch)] = "[" + mergedPR(featBranch) + "]"
	if err := e.run(false, "", "abort", "--yes"); err == nil || !strings.Contains(err.Error(), "merged") {
		t.Errorf("merged: %v", err)
	}
	untouched(t, e)

	e, _ = abortEnv(t)
	if err := os.WriteFile(filepath.Join(e.dir, "work.txt"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "abort", "--yes"); err == nil {
		t.Error("a dirty tree must stop it")
	}
	untouched(t, e)

	e, _ = abortEnv(t)
	gitIn(t, e.dir, "switch", "-q", "develop")
	if err := e.run(false, "", "abort", "--yes"); err == nil {
		t.Error("develop cannot be aborted")
	}
	untouched(t, e)
}

func TestAbortCanBeRunAgainAfterAFailedStep(t *testing.T) {
	e, _ := abortEnv(t)
	hook := filepath.Join(e.bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "abort", "--yes"); err == nil {
		t.Fatal("a refused delete must be reported")
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != featBranch {
		t.Fatalf("it must stay on the branch to be re-run, on %q", got)
	}
	// the PR is closed now, and was never merged
	e.pages[e.prList(featBranch)] = "[]"
	e.pages[e.allPRs(featBranch)] = "[]"
	e.patches = nil
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "abort", "--yes"); err != nil {
		t.Fatal(err)
	}
	if len(e.patches) != 0 || strings.Contains(localBranches(t, e.dir), featBranch) {
		t.Errorf("patches = %v, branches = %q", e.patches, localBranches(t, e.dir))
	}
}

// pushWhileAsked is a user who takes long enough to answer for somebody else to
// push to the branch.
type pushWhileAsked struct {
	push func()
	r    *strings.Reader
}

func (p *pushWhileAsked) Read(b []byte) (int, error) {
	if p.push != nil {
		p.push()
		p.push = nil
	}
	return p.r.Read(b)
}

func TestAbortKeepsACommitPushedWhileItWasAsking(t *testing.T) {
	e, _ := abortEnv(t)
	e.in = &pushWhileAsked{r: strings.NewReader("y\n"), push: func() { e.serverCommit(t, featBranch, "late.txt", "x") }}
	if err := e.run(true, "", "abort"); err == nil || !strings.Contains(err.Error(), "commits") {
		t.Fatalf("err = %v", err)
	}
	untouched(t, e)
}

// The remote branch is deleted only if it is still where it was looked at.
func TestAbortKeepsACommitPushedWhileThePRWasBeingClosed(t *testing.T) {
	e, _ := abortEnv(t)
	var theirs string
	e.onPatch = func() { theirs = e.serverCommit(t, featBranch, "late.txt", "x") }
	if err := e.run(false, "", "abort", "--yes"); err == nil {
		t.Fatal("the branch moved: abort must fail")
	}
	if theirs == "" || e.originTip(t, featBranch) != theirs {
		t.Error("their commit must survive")
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != featBranch {
		t.Errorf("it must stay on the branch to be re-run, on %q", got)
	}
}

func TestAbortStopsBeforeClosingWhenItCannotReturnToTheBase(t *testing.T) {
	e, tip := abortEnv(t)
	gitIn(t, e.dir, "worktree", "add", "-q", filepath.Join(t.TempDir(), "wt"), "develop")
	if err := e.run(false, "", "abort", "--yes"); err == nil {
		t.Fatal("develop is busy in another worktree")
	}
	untouched(t, e)
	if e.originTip(t, featBranch) != tip {
		t.Error("the remote branch must stay")
	}
}
