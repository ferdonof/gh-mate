package cmd

import (
	"path/filepath"
	"strings"
	"testing"
)

// state is everything a dry run must leave alone: both sets of branches, the
// checkout, the files and what was sent to GitHub.
func state(t *testing.T, e *startEnv) string {
	t.Helper()
	return strings.Join([]string{
		gitIn(t, e.dir, "for-each-ref", "refs/heads"),
		gitIn(t, e.bare, "for-each-ref"),
		gitIn(t, e.dir, "branch", "--show-current"),
		gitIn(t, e.dir, "status", "--porcelain"),
		strings.Join(e.puts, "\n"),
		strings.Join(e.posts, "\n"),
		strings.Join(e.patches, "\n"),
	}, "\n--\n")
}

// dryRun runs the command with --dry-run in a terminal that would answer yes,
// and fails if anything changed.
func dryRun(t *testing.T, e *startEnv, args ...string) (string, error) {
	t.Helper()
	before := state(t, e)
	err := e.run(true, "y\ny\n", append(args, "--dry-run")...)
	if after := state(t, e); after != before {
		t.Errorf("a dry run changed something:\n%s\nwas:\n%s", after, before)
	}
	return e.out.String(), err
}

func wants(t *testing.T, out string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(out, p) {
			t.Errorf("output lacks %q:\n%s", p, out)
		}
	}
}

func TestDryRunStart(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/create-login")
	out, err := dryRun(t, e, "start", "feature", "create login")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would create the branch feature/create-login from develop", "Would push", `Would open a draft PR into develop titled "Create login"`, "Dry run: nothing was changed")
}

func TestDryRunStartBranchOnly(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/create-login")
	out, err := dryRun(t, e, "start", "feature", "create login", "--branch-only")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would create the branch feature/create-login from develop", "Dry run: nothing was changed")
	if strings.Contains(out, "Would push") || strings.Contains(out, "draft PR") {
		t.Errorf("--branch-only pushes nothing: %s", out)
	}
}

func TestDryRunFinishSaysWhatItWouldMerge(t *testing.T) {
	e, _ := finishEnv(t)
	out, err := dryRun(t, e, "finish")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would merge PR #7 into develop (squash)", "Would delete the remote branch "+featBranch, "Would switch the clone to develop and update it", "Would delete the local branch "+featBranch, "Dry run: nothing was changed")
}

// The same gate as the real run: not ready is not ready.
func TestDryRunFinishStopsWhereTheRealOneWould(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, `[]`)
	out, err := dryRun(t, e, "finish")
	if err == nil {
		t.Fatal("must stop")
	}
	wants(t, out, "approving review")
}

func TestDryRunFinishARelease(t *testing.T) {
	e, _ := releaseFinish(t)
	out, err := dryRun(t, e, "finish", "--pr", "7")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "(merge)", "Would tag the merge commit, publish the GitHub Release and open the sync PR")
}

func TestDryRunAbort(t *testing.T) {
	e, _ := abortEnv(t)
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "not pushed")
	out, err := dryRun(t, e, "abort")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "1 commit(s) that were never pushed", "Would close PR #7", "Would delete the remote branch "+featBranch, "Would switch to develop and delete the local branch "+featBranch, "Dry run: nothing was changed")
	if strings.Contains(out, "[y/N]") {
		t.Errorf("a dry run asks nothing: %s", out)
	}
}

func TestDryRunCleanup(t *testing.T) {
	e := cleanupEnv(t)
	out, err := dryRun(t, e, "cleanup", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Local branches to delete:", "chore/merged (PR #7 merged)", "Dry run: nothing was changed")
}

// Defence in depth: whatever a command forgets, GitHub cannot be written to.
func TestReadOnlyClientRefusesEveryWrite(t *testing.T) {
	r := readOnlyREST{}
	g := readOnlyGraphQL{}
	for name, err := range map[string]error{
		"post":    r.Post("x", nil, nil),
		"put":     r.Put("x", nil, nil),
		"patch":   r.Patch("x", nil, nil),
		"graphql": g.Do("mutation { x }", nil, nil),
	} {
		if err == nil || !strings.Contains(err.Error(), "dry run") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestDryRunStartRefusesABranchBusyInAnotherWorktree(t *testing.T) {
	for _, extra := range [][]string{nil, {"--branch-only"}} {
		e := newStartEnv(t)
		e.serve("feature/create-login")
		gitIn(t, e.dir, "worktree", "add", "-q", "-b", "feature/create-login", filepath.Join(t.TempDir(), "other"), "origin/develop")
		_, err := dryRun(t, e, append([]string{"start", "feature", "create login"}, extra...)...)
		if err == nil || !strings.Contains(err.Error(), "another worktree") {
			t.Errorf("%v: err = %v", extra, err)
		}
	}
}

// A branch left on origin with nothing over its base still gets the commit.
func TestDryRunStartMentionsTheEmptyCommitOfARemoteOnlyBranch(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/create-login")
	gitIn(t, e.dir, "push", "-q", "origin", "origin/develop:refs/heads/feature/create-login")
	out, err := dryRun(t, e, "start", "feature", "create login")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would check out origin's branch", "Would add an empty commit")
}

// With unmerged local commits finish still leaves the branch, but keeps it.
func TestDryRunFinishSaysItLeavesABranchItKeeps(t *testing.T) {
	e, _ := finishEnv(t)
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "only here")
	out, err := dryRun(t, e, "finish")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would switch the clone to develop", "Would keep the local branch "+featBranch)
}

// The commands return before writing; this proves the second guard is wired.
func TestDryRunGivesTheCommandReadOnlyClients(t *testing.T) {
	e := newStartEnv(t)
	if err := e.run(false, "", "writes", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if n := len(e.posts) + len(e.puts) + len(e.patches); n != 0 {
		t.Errorf("%d writes reached the API", n)
	}
}

func TestDryRunFinishSaysWhenAnotherWorktreeHoldsTheLandingBranch(t *testing.T) {
	e, _ := finishEnv(t)
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "worktree", "add", "-q", other, "develop")
	out, err := dryRun(t, e, "finish")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would leave the clone on "+featBranch, "another worktree", other)
	if strings.Contains(out, "Would switch the clone to develop") {
		t.Errorf("the real run would not switch:\n%s", out)
	}
}

func TestDryRunFinishSaysWhenAnotherWorktreeHoldsTheLocalBranch(t *testing.T) {
	e, _ := finishEnv(t)
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "switch", "-q", "develop")
	gitIn(t, e.dir, "worktree", "add", "-q", other, featBranch)
	e.pages[prPath] = e.pages[e.prList(featBranch)]
	e.pages[prPath] = strings.TrimSuffix(strings.TrimPrefix(e.pages[prPath], "["), "]")
	out, err := dryRun(t, e, "finish", "--pr", "7")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would keep the local branch "+featBranch, "another worktree", other)
	if strings.Contains(out, "Would delete the local branch") {
		t.Errorf("the real run keeps it:\n%s", out)
	}
}

func TestDryRunCleanupKeepsABranchAnotherWorktreeHas(t *testing.T) {
	e := cleanupEnv(t)
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "worktree", "add", "-q", other, "chore/merged")
	out, err := dryRun(t, e, "cleanup")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Kept chore/merged", "another worktree", other, "chore/closed (PR #7 closed)")
	if strings.Contains(out, "chore/merged (PR #7 merged)") {
		t.Errorf("the real run does not delete it:\n%s", out)
	}
}
