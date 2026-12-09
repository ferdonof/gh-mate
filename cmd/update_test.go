package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// serverCommit plays somebody else: it pushes one commit to a branch of origin.
func (e *startEnv) serverCommit(t *testing.T, branch, file, content string) string {
	t.Helper()
	srv := filepath.Join(t.TempDir(), "srv")
	gitIn(t, filepath.Dir(srv), "clone", "-q", e.bare, srv)
	gitIn(t, srv, "config", "user.name", "other")
	gitIn(t, srv, "config", "user.email", "other@example.com")
	gitIn(t, srv, "switch", "-q", branch)
	if err := os.WriteFile(filepath.Join(srv, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, srv, "add", file)
	gitIn(t, srv, "commit", "-q", "-m", "theirs "+file)
	gitIn(t, srv, "push", "-q", "origin", branch)
	return gitIn(t, srv, "rev-parse", "HEAD")
}

func (e *startEnv) originTip(t *testing.T, branch string) string {
	t.Helper()
	return gitIn(t, e.bare, "rev-parse", "refs/heads/"+branch)
}

// updateEnv is a feature branch with an open PR, behind develop by one commit.
// The branch starts with an empty commit, as gh mate start leaves it.
func updateEnv(t *testing.T, draft bool) *startEnv {
	t.Helper()
	e := newStartEnv(t)
	gitIn(t, e.dir, "switch", "-q", "-c", featBranch)
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "chore: start "+featBranch)
	if err := os.WriteFile(filepath.Join(e.dir, "work.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.dir, "add", "work.txt")
	gitIn(t, e.dir, "commit", "-q", "-m", "work")
	gitIn(t, e.dir, "push", "-q", "-u", "origin", featBranch)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", e.originTip(t, featBranch), draft) + "]"
	e.pages[cfgDevelop] = "HTTP 404"
	e.serverCommit(t, "develop", "theirs.txt", "theirs")
	return e
}

func subjects(t *testing.T, dir, rangeSpec string) string {
	t.Helper()
	return strings.ReplaceAll(gitIn(t, dir, "log", "--format=%s", rangeSpec), "\n", " | ")
}

func TestUpdateRebasesADraftAndKeepsTheStartCommit(t *testing.T) {
	e := updateEnv(t, true)
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	if got, want := subjects(t, e.bare, "develop.."+featBranch), "work | chore: start "+featBranch; got != want {
		t.Errorf("origin's branch = %q, want %q", got, want)
	}
	if e.originTip(t, featBranch) != gitIn(t, e.dir, "rev-parse", "HEAD") {
		t.Error("the rebased branch must be pushed")
	}
}

func TestUpdateMergesOnceThePullRequestIsReady(t *testing.T) {
	e := updateEnv(t, false)
	before := e.originTip(t, featBranch)
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	tip := e.originTip(t, featBranch)
	if got := gitIn(t, e.bare, "log", "-1", "--format=%s", tip); got != "chore: merge develop into "+featBranch {
		t.Errorf("subject = %q", got)
	}
	gitIn(t, e.bare, "merge-base", "--is-ancestor", before, tip) // history was not rewritten
}

func TestUpdateFlagsChooseTheStrategy(t *testing.T) {
	e := updateEnv(t, false)
	if err := e.run(false, "", "update", "--rebase"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(subjects(t, e.bare, "develop.."+featBranch), "merge") {
		t.Error("--rebase must not merge")
	}
	e = updateEnv(t, true)
	if err := e.run(false, "", "update", "--merge"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(subjects(t, e.bare, "develop.."+featBranch), "chore: merge develop") {
		t.Error("--merge must merge")
	}
	if err := e.run(false, "", "update", "--merge", "--rebase"); err == nil {
		t.Error("both flags at once must fail")
	}
}

func TestUpdateWithNothingNewPushesNothing(t *testing.T) {
	e := updateEnv(t, true)
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	tip := e.originTip(t, featBranch)
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "already up to date") || e.originTip(t, featBranch) != tip {
		t.Errorf("out = %q", e.out)
	}
}

func TestUpdateNeverOverwritesCommitsItDoesNotHave(t *testing.T) {
	e := updateEnv(t, true)
	theirs := e.serverCommit(t, featBranch, "extra.txt", "x")
	local := gitIn(t, e.dir, "rev-parse", "HEAD")
	err := e.run(false, "", "update")
	if err == nil || !strings.Contains(err.Error(), "commits") {
		t.Fatalf("err = %v", err)
	}
	if e.originTip(t, featBranch) != theirs || gitIn(t, e.dir, "rev-parse", "HEAD") != local {
		t.Error("nothing may change")
	}
}

func TestUpdateStopsOnAConflictAndSaysHowToFinish(t *testing.T) {
	for _, c := range []struct {
		draft bool
		words []string
	}{
		{true, []string{"git rebase --continue", "git rebase --abort", "--force-with-lease=" + featBranch + ":"}},
		{false, []string{"git commit", "git merge --abort", "git push origin " + featBranch}},
	} {
		e := updateEnv(t, c.draft)
		before := e.originTip(t, featBranch)
		e.serverCommit(t, "develop", "work.txt", "conflicting")
		err := e.run(false, "", "update")
		if err == nil {
			t.Fatal("a conflict must stop the command")
		}
		for _, w := range c.words {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("draft=%v: the error lacks %q: %v", c.draft, w, err)
			}
		}
		if e.originTip(t, featBranch) != before {
			t.Error("nothing is pushed on a conflict")
		}
		if err := e.run(false, "", "update"); err == nil || !strings.Contains(err.Error(), "in progress") {
			t.Errorf("a rerun during the conflict: %v", err)
		}
	}
}

func TestUpdateRefusesWhatItMustNotTouch(t *testing.T) {
	e := updateEnv(t, true)
	gitIn(t, e.dir, "switch", "-q", "develop")
	if err := e.run(false, "", "update"); err == nil {
		t.Error("develop is never rewritten")
	}

	e = updateEnv(t, true)
	if err := os.WriteFile(filepath.Join(e.dir, "work.txt"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "update"); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("dirty tree: %v", err)
	}

	e = updateEnv(t, true)
	e.pages[e.prList(featBranch)] = "[]"
	if err := e.run(false, "", "update"); err == nil {
		t.Error("without an open PR there is nothing to update against")
	}

	e = updateEnv(t, true)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "main", e.originTip(t, featBranch), true) + "]"
	e.pages[cfgMain] = "HTTP 404"
	before := e.originTip(t, featBranch)
	if err := e.run(false, "", "update"); err == nil || e.originTip(t, featBranch) != before {
		t.Errorf("a PR into the wrong branch: %v", err)
	}
}

// otherClone is somebody else's clone of origin, on develop.
func (e *startEnv) otherClone(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "clone", "-q", e.bare, dir)
	gitIn(t, dir, "config", "user.name", "o")
	gitIn(t, dir, "config", "user.email", "o@example.com")
	return dir
}

// A commit that develop picked and then reverted counts as "already applied" for
// a plain rebase, which would drop it.
func TestUpdateKeepsWorkThatDevelopPickedAndReverted(t *testing.T) {
	e := updateEnv(t, true)
	o := e.otherClone(t)
	gitIn(t, o, "cherry-pick", "origin/"+featBranch)
	gitIn(t, o, "revert", "--no-edit", "HEAD")
	gitIn(t, o, "push", "-q", "origin", "develop")
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.bare, "cat-file", "-e", featBranch+":work.txt")
}

// A rebase rebuilds merge commits away, with whatever was fixed inside them.
func TestUpdateRefusesToRebaseABranchWithMergeCommits(t *testing.T) {
	e := updateEnv(t, true)
	gitIn(t, e.dir, "fetch", "-q", "origin")
	gitIn(t, e.dir, "merge", "-q", "--no-commit", "--no-ff", "origin/develop")
	if err := os.WriteFile(filepath.Join(e.dir, "in-merge.txt"), []byte("fix"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.dir, "add", "in-merge.txt")
	gitIn(t, e.dir, "commit", "-q", "-m", "merge with a fix")
	gitIn(t, e.dir, "push", "-q", "origin", featBranch)
	e.serverCommit(t, "develop", "more.txt", "m")
	before := e.originTip(t, featBranch)
	if err := e.run(false, "", "update"); err == nil || !strings.Contains(err.Error(), "--merge") {
		t.Fatalf("err = %v", err)
	}
	if e.originTip(t, featBranch) != before {
		t.Error("nothing may be pushed")
	}
	if err := e.run(false, "", "update", "--merge"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.bare, "cat-file", "-e", featBranch+":in-merge.txt")
}

func TestUpdateWorksWhateverTheUsersGitConfiguration(t *testing.T) {
	for _, c := range []struct {
		draft      bool
		key, value string
	}{
		{false, "merge.ff", "only"},
		{true, "rebase.backend", "apply"},
	} {
		e := updateEnv(t, c.draft)
		gitIn(t, e.dir, "config", c.key, c.value)
		if err := e.run(false, "", "update"); err != nil {
			t.Errorf("%s=%s: %v", c.key, c.value, err)
		}
	}
}

func TestUpdateNeverPublishesLocalTags(t *testing.T) {
	for _, draft := range []bool{true, false} {
		e := updateEnv(t, draft)
		gitIn(t, e.dir, "config", "push.followTags", "true")
		gitIn(t, e.dir, "tag", "-a", "-m", "mine", "private-tag", "HEAD")
		if err := e.run(false, "", "update", "--merge"); err != nil {
			t.Fatal(err)
		}
		if got := gitIn(t, e.bare, "tag"); got != "" {
			t.Errorf("draft=%v: origin got the tags %q", draft, got)
		}
	}
}

// A release is cut from develop: rebasing it on main would rewrite develop's commits.
func TestUpdateAlwaysMergesIntoARelease(t *testing.T) {
	const rel = "release/billing-1.5.0"
	e := newStartEnv(t)
	tip := e.workBranch(t, rel, "develop")
	e.pages[e.prList(rel)] = "[" + openPR(rel, "main", tip, true) + "]"
	e.pages[cfgMain] = "HTTP 404"
	e.serverCommit(t, "main", "hotfix.txt", "h")
	if err := e.run(false, "", "update", "--rebase"); err == nil || e.originTip(t, rel) != tip {
		t.Fatalf("a release is never rebased: %v", err)
	}
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.bare, "merge-base", "--is-ancestor", tip, rel)
}

func TestUpdateSaysWhenACommitIsStillToBePushed(t *testing.T) {
	e := updateEnv(t, false)
	gitIn(t, e.dir, "fetch", "-q", "origin")
	gitIn(t, e.dir, "merge", "-q", "--no-edit", "origin/develop") // merged, push failed
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "git push origin "+featBranch) {
		t.Errorf("out = %q", e.out)
	}
}

func TestUpdateDryRunSaysWhatItWouldDoAndChangesNothing(t *testing.T) {
	for _, c := range []struct {
		draft bool
		want  string
	}{{true, "Would rebase " + featBranch + " on origin/develop"}, {false, "Would merge origin/develop into " + featBranch}} {
		e := updateEnv(t, c.draft)
		tip, before := gitIn(t, e.dir, "rev-parse", "HEAD"), e.originTip(t, featBranch)
		if err := e.run(false, "", "update", "--dry-run"); err != nil {
			t.Fatal(err)
		}
		if out := e.out.String(); !strings.Contains(out, c.want) || !strings.Contains(out, dryRunDone) {
			t.Errorf("draft=%v: output = %q", c.draft, out)
		}
		if gitIn(t, e.dir, "rev-parse", "HEAD") != tip || e.originTip(t, featBranch) != before || gitIn(t, e.dir, "status", "--porcelain") != "" {
			t.Errorf("draft=%v: a dry run changes nothing", c.draft)
		}
	}
}

// The base is origin's, never the local copy: a local develop that is behind
// and held by another worktree must change nothing.
func TestUpdateUsesOriginsBaseEvenWhenTheLocalOneIsBehindAndHeldElsewhere(t *testing.T) {
	e := updateEnv(t, true)
	gitIn(t, e.dir, "worktree", "add", "-q", filepath.Join(t.TempDir(), "other"), "develop")
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	if got, want := subjects(t, e.bare, "develop.."+featBranch), "work | chore: start "+featBranch; got != want {
		t.Errorf("origin's branch = %q, want %q", got, want)
	}
	if gitIn(t, e.dir, "rev-parse", "develop") == e.originTip(t, "develop") {
		t.Error("the local develop is another worktree's and must not move")
	}
}
