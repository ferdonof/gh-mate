package cmd

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func pastPR(branch, sha string, merged bool) string {
	at := "null"
	if merged {
		at = `"2026-12-01T00:00:00Z"`
	}
	return fmt.Sprintf(`{"number":7,"state":"closed","merged_at":%s,"head":{"ref":%q,"sha":%q,"repo":{"full_name":"acme/gh-mate"}},"base":{"ref":"develop"}}`, at, branch, sha)
}

// cleanupEnv holds one local branch of every kind cleanup has to tell apart.
func cleanupEnv(t *testing.T) *startEnv {
	t.Helper()
	e := newStartEnv(t)
	serve := func(branch, answer string) { e.pages[e.allPRs(branch)] = answer }

	serve("chore/merged", "["+pastPR("chore/merged", e.workBranch(t, "chore/merged", "develop"), true)+"]")
	serve("chore/closed", "["+pastPR("chore/closed", e.workBranch(t, "chore/closed", "develop"), false)+"]")
	serve("chore/open", "["+openPR("chore/open", "develop", e.workBranch(t, "chore/open", "develop"), true)+"]")

	// merged, then one more commit that was never pushed
	serve("chore/extra", "["+pastPR("chore/extra", e.workBranch(t, "chore/extra", "develop"), true)+"]")
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "only here")

	// the clone is one commit behind the head that was merged
	head := e.workBranch(t, "chore/behind", "develop")
	gitIn(t, e.dir, "reset", "-q", "--hard", "HEAD~1")
	serve("chore/behind", "["+pastPR("chore/behind", head, true)+"]")

	// a head this clone never had
	e.workBranch(t, "chore/unknown", "develop")
	serve("chore/unknown", "["+pastPR("chore/unknown", strings.Repeat("d", 40), true)+"]")

	gitIn(t, e.dir, "switch", "-q", "develop")
	gitIn(t, e.dir, "branch", "chore/fresh")
	serve("chore/fresh", "[]")
	gitIn(t, e.dir, "branch", "scratch")

	serve("chore/current", "["+pastPR("chore/current", e.workBranch(t, "chore/current", "develop"), true)+"]")
	return e
}

func TestCleanupDeletesOnlyBranchesWhoseWorkIsInAFinishedPR(t *testing.T) {
	e := cleanupEnv(t)
	if err := e.run(true, "y\n", "cleanup"); err != nil {
		t.Fatal(err)
	}
	want := "chore/current\nchore/extra\nchore/fresh\nchore/open\nchore/unknown\ndevelop\nscratch"
	if got := localBranches(t, e.dir); got != want {
		t.Errorf("branches = %q, want %q", got, want)
	}
	out := e.out.String()
	for _, w := range []string{"chore/merged (PR #7 merged)", "chore/closed (PR #7 closed)", "chore/behind (PR #7 merged)", "Kept chore/extra", "Kept chore/unknown"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func TestCleanupDeletesNothingWithoutAYes(t *testing.T) {
	e := cleanupEnv(t)
	before := localBranches(t, e.dir)
	if err := e.run(true, "n\n", "cleanup"); err == nil {
		t.Error("a no must stop it")
	}
	if !strings.Contains(e.out.String(), "chore/merged") {
		t.Error("the branches are listed before asking")
	}
	if err := e.run(false, "", "cleanup"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal: %v", err)
	}
	if got := localBranches(t, e.dir); got != before {
		t.Errorf("branches = %q", got)
	}
	if err := e.run(false, "", "cleanup", "--yes"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(localBranches(t, e.dir), "chore/merged") {
		t.Error("--yes must delete")
	}
}

func TestCleanupDeletesNothingWhenTheAPIFails(t *testing.T) {
	e := cleanupEnv(t)
	e.pages[e.allPRs("chore/open")] = "HTTP 500"
	before := localBranches(t, e.dir)
	if err := e.run(false, "", "cleanup", "--yes"); err == nil {
		t.Fatal("an unreadable PR list must fail")
	}
	if got := localBranches(t, e.dir); got != before {
		t.Errorf("branches = %q", got)
	}
}

func TestCleanupWithNothingToDeleteDoesNotAsk(t *testing.T) {
	e := newStartEnv(t)
	if err := e.run(false, "", "cleanup"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "Nothing to clean up") {
		t.Errorf("out = %q", e.out)
	}
}

func TestCleanupKeepsABranchAnotherWorktreeHasAndDeletesTheRest(t *testing.T) {
	e := cleanupEnv(t)
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "worktree", "add", "-q", other, "chore/merged")
	if err := e.run(true, "y\n", "cleanup"); err != nil {
		t.Fatalf("a branch kept for a worktree is not a failure: %v", err)
	}
	if gitIn(t, e.dir, "branch", "--list", "chore/merged") == "" {
		t.Error("chore/merged is checked out elsewhere, so it must stay")
	}
	if gitIn(t, e.dir, "branch", "--list", "chore/closed") != "" {
		t.Error("the rest must still be deleted")
	}
	out := e.out.String()
	if !strings.Contains(out, "Kept chore/merged") || !strings.Contains(out, "another worktree") || !strings.Contains(out, other) {
		t.Errorf("it must say which worktree holds the branch:\n%s", out)
	}
	if strings.Contains(e.errOut.String(), "cannot delete branch") {
		t.Errorf("git's own message must not leak: %q", e.errOut)
	}
}
