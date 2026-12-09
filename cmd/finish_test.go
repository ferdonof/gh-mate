package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	mergePath  = "repos/acme/gh-mate/pulls/7/merge"
	featBranch = "feature/proj-31-login"
)

func openPR(head, base, sha string, draft bool, labels ...string) string {
	var ls []string
	for _, l := range labels {
		ls = append(ls, fmt.Sprintf(`{"name":%q}`, l))
	}
	return fmt.Sprintf(`{"number":7,"state":"open","draft":%t,"node_id":"PR_node1","html_url":"https://github.com/acme/gh-mate/pull/7","head":{"ref":%q,"sha":%q,"repo":{"full_name":"acme/gh-mate"}},"base":{"ref":%q},"labels":[%s]}`,
		draft, head, sha, base, strings.Join(ls, ","))
}

// workBranch creates the branch in the clone with one commit, publishes it and
// leaves the clone on it. It returns the tip.
func (e *startEnv) workBranch(t *testing.T, branch, base string) string {
	t.Helper()
	gitIn(t, e.dir, "switch", "-q", base)
	gitIn(t, e.dir, "switch", "-q", "-c", branch)
	if err := os.WriteFile(filepath.Join(e.dir, "work.txt"), []byte(branch), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.dir, "add", "work.txt")
	gitIn(t, e.dir, "commit", "-q", "-m", "work")
	gitIn(t, e.dir, "push", "-q", "-u", "origin", branch)
	return gitIn(t, e.dir, "rev-parse", "HEAD")
}

// serverMerge plays GitHub: it merges the branch into target in the bare
// repository, squashed or with a merge commit, and returns the new tip.
func (e *startEnv) serverMerge(t *testing.T, branch, target, method string) string {
	t.Helper()
	srv := filepath.Join(t.TempDir(), "srv")
	gitIn(t, filepath.Dir(srv), "clone", "-q", e.bare, srv)
	gitIn(t, srv, "config", "user.name", "gh")
	gitIn(t, srv, "config", "user.email", "gh@example.com")
	gitIn(t, srv, "switch", "-q", target)
	if method == "squash" {
		gitIn(t, srv, "merge", "-q", "--squash", "origin/"+branch)
		gitIn(t, srv, "commit", "-q", "-m", "squashed (#7)")
	} else {
		gitIn(t, srv, "merge", "-q", "--no-ff", "-m", "merged (#7)", "origin/"+branch)
	}
	gitIn(t, srv, "push", "-q", "origin", target)
	return gitIn(t, srv, "rev-parse", "HEAD")
}

// finishEnv serves a ready feature PR on the current branch: green checks and
// one approval. The merge is played against the real bare repository.
func finishEnv(t *testing.T) (*startEnv, string) {
	e := newStartEnv(t)
	tip := e.workBranch(t, featBranch, "develop")
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, false) + "]"
	e.pages[cfgDevelop] = base64File("[services]\n    list = billing\n")
	e.serveGate(tip, `{"total_count":1,"check_runs":[{"name":"build","status":"completed","conclusion":"success"}]}`,
		`{"total_count":0,"statuses":[]}`, approval(tip))
	e.putPages = map[string]string{mergePath: ""}
	e.onPut = func(string) { e.serverMerge(t, featBranch, "develop", "squash") }
	return e, tip
}

// approval is a review that counts: of sha, by a collaborator.
func approval(sha string) string {
	return `[{"user":{"login":"ann"},"state":"APPROVED","commit_id":"` + sha + `","author_association":"COLLABORATOR"}]`
}

const greenRuns = `{"total_count":1,"check_runs":[{"name":"build","status":"completed","conclusion":"success"}]}`

func (e *startEnv) serveGate(sha, runs, statuses, reviews string) {
	e.pages["repos/acme/gh-mate/commits/"+sha+"/check-runs?per_page=100"] = runs
	e.pages["repos/acme/gh-mate/commits/"+sha+"/status?per_page=100"] = statuses
	e.pages["repos/acme/gh-mate/pulls/7/reviews?per_page=100"] = reviews
	for _, branch := range []string{"develop", "main"} {
		e.require(branch, "", "[]")
	}
}

func TestFinishMergesPinnedToTheCheckedHeadDeletesTheBranchesAndLandsOnTheTarget(t *testing.T) {
	e, tip := finishEnv(t)
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err)
	}
	want := mergePath + ` {"merge_method":"squash","sha":"` + tip + `"}`
	if len(e.puts) != 1 || e.puts[0] != want {
		t.Errorf("puts = %v, want %s", e.puts, want)
	}
	if e.onOrigin(t, featBranch) {
		t.Error("the remote branch must be deleted")
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "develop" {
		t.Errorf("must end on develop, on %q", got)
	}
	if gitIn(t, e.dir, "rev-parse", "HEAD") != gitIn(t, e.bare, "rev-parse", "develop") {
		t.Error("develop must be fast-forwarded to the merge")
	}
	if gitIn(t, e.dir, "branch", "--list", featBranch) != "" {
		t.Error("the local branch must be deleted")
	}
	if len(e.posts) != 0 {
		t.Errorf("a feature is not tagged: %v", e.posts)
	}
}

func TestFinishStopsAndListsWhatIsMissingWithoutWriting(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.serveGate(tip, `{"total_count":1,"check_runs":[{"name":"build","status":"in_progress","conclusion":null}]}`, `{"total_count":0,"statuses":[]}`, `[]`)
	err := e.run(false, "", "finish")
	if err == nil {
		t.Fatal("must stop")
	}
	out := e.out.String()
	for _, w := range []string{"draft", `"build"`, "approving review"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	if len(e.puts)+len(e.posts) != 0 || !e.onOrigin(t, featBranch) {
		t.Errorf("nothing may be written: %v %v", e.puts, e.posts)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != featBranch {
		t.Errorf("the clone must stay where it was, on %q", got)
	}
}

func TestFinishUnreviewedMergesWithoutAnApprovalButNotPastAChangeRequest(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, `[]`)
	if err := e.run(false, "", "finish"); err == nil {
		t.Fatal("without --unreviewed an approval is required")
	}
	if err := e.run(false, "", "finish", "--unreviewed"); err != nil {
		t.Fatal(err)
	}
	if len(e.puts) != 1 {
		t.Errorf("puts = %v", e.puts)
	}

	e, tip = finishEnv(t)
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, `[{"user":{"login":"bob"},"state":"CHANGES_REQUESTED"}]`)
	if err := e.run(false, "", "finish", "--unreviewed"); err == nil || len(e.puts) != 0 {
		t.Errorf("a requested change always stops: %v %v", err, e.puts)
	}
}

func TestFinishWithoutAnyCheckStopsUnlessToldThereAreNone(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, `{"total_count":0,"check_runs":[]}`, `{"total_count":0,"statuses":[]}`, approval(tip))
	if err := e.run(false, "", "finish"); err == nil || len(e.puts) != 0 || !e.onOrigin(t, featBranch) {
		t.Fatalf("no check is not a pass: %v %v", err, e.puts)
	}
	if !strings.Contains(e.out.String(), "--no-checks") {
		t.Errorf("the way out must be named: %q", e.out)
	}
	if err := e.run(false, "", "finish", "--no-checks"); err != nil {
		t.Fatal(err)
	}
	if len(e.puts) != 1 {
		t.Errorf("puts = %v", e.puts)
	}
}

func TestFinishRefusesAPRThatBreaksTheModelBeforeMerging(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "main", tip, false) + "]"
	e.pages[cfgMain] = base64File("[services]\n    list = billing\n")
	err := e.run(false, "", "finish")
	if err == nil || len(e.puts) != 0 {
		t.Fatalf("a feature aimed at main must not merge: %v %v", err, e.puts)
	}
	if !strings.Contains(e.out.String(), "[target]") {
		t.Errorf("the broken rule must be listed: %q", e.out)
	}
}

func TestFinishRefusesAHeadFromAnotherRepository(t *testing.T) {
	e, tip := finishEnv(t)
	forked := strings.Replace(openPR(featBranch, "develop", tip, false), `"full_name":"acme/gh-mate"`, `"full_name":"mallory/gh-mate"`, 1)
	e.pages[e.prList(featBranch)] = "[" + forked + "]"
	if err := e.run(false, "", "finish"); err == nil || len(e.puts) != 0 || !e.onOrigin(t, featBranch) {
		t.Errorf("a fork must not be merged or have a branch deleted: %v", err)
	}
}

func TestFinishNeverMergesOrDeletesDevelop(t *testing.T) {
	e := newStartEnv(t)
	gitIn(t, e.dir, "switch", "-q", "develop")
	tip := gitIn(t, e.dir, "rev-parse", "HEAD")
	e.pages[e.prList("develop")] = "[" + openPR("develop", "main", tip, false) + "]"
	e.pages[cfgMain] = base64File("[services]\n    list = billing\n")
	if err := e.run(false, "", "finish"); err == nil || len(e.puts) != 0 || !e.onOrigin(t, "develop") {
		t.Errorf("develop is not finished by gh mate: %v", err)
	}
}

func TestFinishKeepsALocalBranchWithUnpublishedCommitsAndSaysSo(t *testing.T) {
	e, tip := finishEnv(t)
	e.onPut = func(string) {
		gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "late local work")
		e.serverMerge(t, featBranch, "develop", "squash")
	}
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err)
	}
	if gitIn(t, e.dir, "branch", "--list", featBranch) == "" {
		t.Error("work that was never published must not be deleted")
	}
	if !strings.Contains(e.errOut.String(), "were not merged") {
		t.Errorf("the user must be told: %q", e.errOut)
	}
	_ = tip
}

func (e *startEnv) onOrigin(t *testing.T, branch string) bool {
	t.Helper()
	return gitIn(t, e.bare, "for-each-ref", "refs/heads/"+branch) != ""
}

func TestFinishKeepsACommitPushedAfterTheMerge(t *testing.T) {
	e, _ := finishEnv(t)
	var late string
	e.onPut = func(string) {
		e.serverMerge(t, featBranch, "develop", "squash")
		late = e.serverCommit(t, featBranch, "late.txt", "x")
	}
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatalf("the merge is done: %v", err)
	}
	if late == "" || !e.onOrigin(t, featBranch) || e.originTip(t, featBranch) != late {
		t.Fatal("a commit that was not merged must survive on origin")
	}
	if !strings.Contains(e.errOut.String(), "was kept") {
		t.Errorf("the user must be told: %q", e.errOut)
	}
}

func TestFinishAcceptsARemoteBranchTheRepositoryAlreadyDeleted(t *testing.T) {
	e, _ := finishEnv(t)
	e.onPut = func(string) {
		e.serverMerge(t, featBranch, "develop", "squash")
		gitIn(t, e.bare, "update-ref", "-d", "refs/heads/"+featBranch)
	}
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.errOut.String(), "warning") {
		t.Errorf("a branch that is gone is done: %q", e.errOut)
	}
}

// refuseRemoteDelete makes the bare repository refuse the deletion of any branch.
func refuseRemoteDelete(t *testing.T, e *startEnv) {
	t.Helper()
	hook := "#!/bin/sh\nwhile read old new ref; do case $new in 0000000000000000000000000000000000000000) exit 1;; esac; done\n"
	if err := os.WriteFile(filepath.Join(e.bare, "hooks", "pre-receive"), []byte(hook), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestFinishDoesNotFailWhenTheRemoteDeleteIsRefused(t *testing.T) {
	e, _ := finishEnv(t)
	refuseRemoteDelete(t, e)
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatalf("the merge is done: %v", err)
	}
	if !e.onOrigin(t, featBranch) || !strings.Contains(e.errOut.String(), "was kept") {
		t.Errorf("warning expected: %q", e.errOut)
	}
}

func TestFinishLeavesALocalCleanupToTheUserWhenTheTreeIsDirty(t *testing.T) {
	e, _ := finishEnv(t)
	if err := os.WriteFile(filepath.Join(e.dir, "a.txt"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatalf("the merge is done: %v", err)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != featBranch {
		t.Errorf("a dirty clone must not be switched, on %q", got)
	}
	if !strings.Contains(e.errOut.String(), "uncommitted") {
		t.Errorf("the user must be told: %q", e.errOut)
	}
}

func TestFinishReportsAMergeThatTheServerRefuses(t *testing.T) {
	e, _ := finishEnv(t)
	e.putPages[mergePath] = "HTTP 405"
	if err := e.run(false, "", "finish"); err == nil {
		t.Fatal("the server's rules still apply")
	}
	if !e.onOrigin(t, featBranch) {
		t.Error("nothing is deleted when the merge failed")
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != featBranch {
		t.Errorf("the clone must stay put, on %q", got)
	}
}

// releaseFinish is a ready release PR: merged with a merge commit into main,
// then tagged by the same command.
func releaseFinish(t *testing.T) (*startEnv, string) {
	e := newStartEnv(t)
	branch := "release/billing-1.5.0"
	tip := e.workBranch(t, branch, "develop")
	e.pages[prPath] = openPR(branch, "main", tip, false, "release-type/minor")
	e.pages[cfgMain] = base64File("[services]\n    list = billing\n")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, approval(tip))
	e.putPages = map[string]string{mergePath: ""}
	e.postPages[refsPost] = `{}`
	e.postPages[releasesPost] = `{"id":1}`
	e.postPages[pullsPost] = prJSON(12, "automated/sync-billing-1.5.0", "develop")
	e.onPut = func(string) {
		sha := e.serverMerge(t, branch, "main", "merge")
		e.pages[prPath] = strings.Replace(mergedPR(branch, "release-type/minor"), mergeSHA, sha, 1)
		e.pages[changelogAt(sha)] = "HTTP 404"
		e.pages["repos/acme/gh-mate/releases/tags/billing/1.5.0"] = "HTTP 404"
		e.pages["repos/acme/gh-mate/git/ref/heads/automated/sync-billing-1.5.0"] = "HTTP 404"
		q := e.prList("automated/sync-billing-1.5.0")
		e.pages[q] = "[]"
		e.pages[strings.Replace(q, "state=open", "state=all", 1)] = "[]"
	}
	return e, branch
}

func TestFinishAReleaseMergesWithAMergeCommitThenTagsAndLandsOnMain(t *testing.T) {
	e, branch := releaseFinish(t)
	if err := e.run(false, "", "finish", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.puts[0], `"merge_method":"merge"`) {
		t.Errorf("a release is merged with a merge commit: %v", e.puts)
	}
	if len(e.posts) != 4 || !strings.Contains(e.posts[0], `"ref":"refs/tags/billing/1.5.0"`) {
		t.Errorf("the tag, the release and the sync PR must follow: %v", e.posts)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "main" {
		t.Errorf("a release lands on main, on %q", got)
	}
	if gitIn(t, e.dir, "branch", "--list", branch) != "" {
		t.Error("the local release branch must be deleted")
	}
}

func TestFinishAHotfixLandsOnDevelop(t *testing.T) {
	e := newStartEnv(t)
	branch := "hotfix/proj-9-urgent"
	tip := e.workBranch(t, branch, "main")
	e.pages[prPath] = openPR(branch, "main", tip, false, "release-type/patch")
	e.pages[cfgMain] = base64File("[services]\n    list = billing\n")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, approval(tip))
	e.putPages = map[string]string{mergePath: ""}
	e.postPages[refsPost] = `{}`
	e.postPages[releasesPost] = `{"id":1}`
	e.postPages[pullsPost] = prJSON(12, "automated/sync-billing-1.4.1", "develop")
	e.onPut = func(string) {
		sha := e.serverMerge(t, branch, "main", "squash")
		e.pages[prPath] = strings.Replace(mergedPR(branch, "release-type/patch"), mergeSHA, sha, 1)
		e.pages[changelogAt(sha)] = "HTTP 404"
		e.pages["repos/acme/gh-mate/releases/tags/billing/1.4.1"] = "HTTP 404"
		e.pages["repos/acme/gh-mate/git/ref/heads/automated/sync-billing-1.4.1"] = "HTTP 404"
		e.pages[e.prList("automated/sync-billing-1.4.1")] = "[]"
		e.pages[strings.Replace(e.prList("automated/sync-billing-1.4.1"), "state=open", "state=all", 1)] = "[]"
	}
	if err := e.run(false, "", "finish", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "develop" {
		t.Errorf("a hotfix lands on develop (design §5), on %q", got)
	}
	if len(e.posts) != 4 {
		t.Errorf("a hotfix is tagged too: %v", e.posts)
	}
}

func TestFinishSaysTheMergeIsDoneWhenTheTagFailsAndHowToFinish(t *testing.T) {
	e, _ := releaseFinish(t)
	e.postPages[refsPost] = "HTTP 500"
	err := e.run(false, "", "finish", "--pr", "7")
	if err == nil {
		t.Fatal("a failed tag is an error")
	}
	for _, w := range []string{"merged", "gh mate tag --pr 7"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error lacks %q: %v", w, err)
		}
	}
	if len(e.puts) != 1 {
		t.Errorf("the merge must not be retried or undone: %v", e.puts)
	}
}

func TestFinishIgnoresAnApprovalOfAnOlderCommitOrByAnOutsider(t *testing.T) {
	for name, reviews := range map[string]func(tip string) string{
		"older commit": func(string) string { return approval(strings.Repeat("2", 40)) },
		"outsider": func(tip string) string {
			return strings.Replace(approval(tip), "COLLABORATOR", "NONE", 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, tip := finishEnv(t)
			e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, reviews(tip))
			if err := e.run(false, "", "finish"); err == nil {
				t.Fatal("must stop")
			}
			if !strings.Contains(e.out.String(), "approving review") {
				t.Errorf("output: %s", e.out.String())
			}
			if len(e.puts)+len(e.posts) != 0 || !e.onOrigin(t, featBranch) {
				t.Errorf("nothing may be written: %v %v", e.puts, e.posts)
			}
		})
	}
}

func TestFinishWithAConventionSquashesUnderThePRTitle(t *testing.T) {
	e, tip := finishEnv(t)
	pr := strings.Replace(openPR(featBranch, "develop", tip, false), `{`, `{"title":"feat: add login",`, 1)
	e.pages[e.prList(featBranch)] = "[" + pr + "]"
	e.pages[cfgDevelop] = base64File("[commits]\n    convention = conventional\n")
	e.pages["repos/acme/gh-mate/pulls/7/commits?per_page=100"] = `[{"commit":{"message":"feat: a\n\nbody"}}]`
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err, e.out.String())
	}
	want := mergePath + ` {"commit_title":"feat: add login (#7)","merge_method":"squash","sha":"` + tip + `"}`
	if len(e.puts) != 1 || e.puts[0] != want {
		t.Errorf("puts = %v, want %s", e.puts, want)
	}
}

// A conflicting PR gets no CI run, so waiting for one never ends. The list of
// PRs does not say it conflicts: only the PR itself does.
func TestFinishSaysAConflictingPRNeedsTheConflictsSolved(t *testing.T) {
	for name, runs := range map[string]string{"no check ran": `{"total_count":0,"check_runs":[]}`, "old checks are green": greenRuns} {
		t.Run(name, func(t *testing.T) {
			e, tip := finishEnv(t)
			e.serveGate(tip, runs, `{"total_count":0,"statuses":[]}`, approval(tip))
			e.pages["repos/acme/gh-mate/pulls/7"] = strings.Replace(openPR(featBranch, "develop", tip, false), `{`, `{"mergeable":false,`, 1)
			if err := e.run(false, "", "finish"); err == nil {
				t.Fatal("must stop")
			}
			out := e.out.String()
			if !strings.Contains(out, `the PR has conflicts with "develop"`) || !strings.Contains(out, "gh mate update") {
				t.Errorf("output: %s", out)
			}
			if strings.Contains(out, "wait for CI") || strings.Contains(out, "--no-checks") {
				t.Errorf("waiting or skipping CI does not solve a conflict: %s", out)
			}
			if len(e.puts)+len(e.posts) != 0 {
				t.Errorf("nothing may be written: %v %v", e.puts, e.posts)
			}
		})
	}
}

// GitHub answers null while it has not computed it: that is not a conflict.
func TestFinishDoesNotCallAnUnknownStateAConflict(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, `{"total_count":0,"check_runs":[]}`, `{"total_count":0,"statuses":[]}`, approval(tip))
	e.pages["repos/acme/gh-mate/pulls/7"] = strings.Replace(openPR(featBranch, "develop", tip, false), `{`, `{"mergeable":null,`, 1)
	if err := e.run(false, "", "finish"); err == nil {
		t.Fatal("must stop")
	}
	if out := e.out.String(); !strings.Contains(out, "wait for CI") || strings.Contains(out, "conflicts") {
		t.Errorf("output: %s", out)
	}
}

func TestFinishSaysWhichWorktreeHoldsTheLandingBranch(t *testing.T) {
	e, _ := finishEnv(t)
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "worktree", "add", "-q", other, "develop")
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatalf("the merge is done: %v", err)
	}
	warn := e.errOut.String()
	if !strings.Contains(warn, "another worktree") || !strings.Contains(warn, other) || strings.Contains(warn, "fatal:") {
		t.Errorf("the warning must name the worktree of develop, not git's text: %q", warn)
	}
}

func TestFinishKeepsTheLocalBranchAnotherWorktreeHasAndSaysSo(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[prPath] = openPR(featBranch, "develop", tip, false)
	e.onPut = func(string) {
		sha := e.serverMerge(t, featBranch, "develop", "squash")
		e.pages[prPath] = strings.Replace(mergedPR(featBranch), mergeSHA, sha, 1)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "switch", "-q", "develop")
	gitIn(t, e.dir, "worktree", "add", "-q", other, featBranch)
	if err := e.run(false, "", "finish", "--pr", "7"); err != nil {
		t.Fatalf("the merge is done: %v", err)
	}
	if gitIn(t, e.dir, "branch", "--list", featBranch) == "" {
		t.Error("a branch checked out elsewhere must stay")
	}
	warn := e.errOut.String()
	if !strings.Contains(warn, "another worktree") || !strings.Contains(warn, other) || strings.Contains(warn, "cannot delete branch") {
		t.Errorf("the warning must name the worktree: %q", warn)
	}
}

// bumpEnv is finishEnv with the answer to the label write, and the number of
// writes that had been made when the merge happened.
func bumpEnv(t *testing.T, labels ...string) (*startEnv, *int) {
	t.Helper()
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, false, labels...) + "]"
	e.postPages["repos/acme/gh-mate/issues/7/labels"] = `[]`
	before := -1
	e.onPut = func(string) {
		before = len(e.posts)
		e.serverMerge(t, featBranch, "develop", "squash")
	}
	return e, &before
}

const bumpPost = "repos/acme/gh-mate/issues/7/labels "

func TestFinishRecordsEachBumpFlagAsALabelBeforeMerging(t *testing.T) {
	for flag, label := range map[string]string{"--major": "bump/major", "--minor": "bump/minor", "--patch": "bump/patch", "--no-bump": "bump/none"} {
		e, before := bumpEnv(t)
		if err := e.run(false, "", "finish", flag); err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		if len(e.posts) != 1 || e.posts[0] != bumpPost+`{"labels":["`+label+`"]}` {
			t.Errorf("%s: posts = %v", flag, e.posts)
		}
		if *before != 1 {
			t.Errorf("%s: the label must be there before the merge (writes at the merge: %d)", flag, *before)
		}
		if !strings.Contains(e.out.String(), "Labelled PR #7 "+label) {
			t.Errorf("%s: it must say what it did:\n%s", flag, e.out)
		}
	}
}

func TestFinishWithoutAFlagWritesNothingAndSaysTheDefault(t *testing.T) {
	e, _ := bumpEnv(t)
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 0 {
		t.Errorf("the default is taken when the release is made, so nothing is written: %v", e.posts)
	}
	out := e.out.String()
	if !strings.Contains(out, "Release impact: minor (the default of a feature branch") || !strings.Contains(out, "--no-bump") {
		t.Errorf("it must say what the merge will count for and how to change it:\n%s", out)
	}
}

func TestFinishKeepsALabelThatAlreadyDecidedIt(t *testing.T) {
	e, _ := bumpEnv(t, "bump/major")
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 0 || !strings.Contains(e.out.String(), "Release impact: major (label bump/major)") {
		t.Errorf("posts = %v\n%s", e.posts, e.out)
	}
	// the same flag again is harmless and writes nothing
	e, _ = bumpEnv(t, "bump/major")
	if err := e.run(false, "", "finish", "--major"); err != nil || len(e.posts) != 0 {
		t.Errorf("err = %v, posts = %v", err, e.posts)
	}
}

func TestFinishRefusesAFlagThatContradictsALabelAndMergesNothing(t *testing.T) {
	e, _ := bumpEnv(t, "bump/major")
	err := e.run(false, "", "finish", "--patch")
	if err == nil || !strings.Contains(err.Error(), "bump/major") || strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("a stale label would win over the flag: err = %v", err)
	}
	if len(e.puts) != 0 || len(e.posts) != 0 {
		t.Errorf("nothing may change: puts %v, posts %v", e.puts, e.posts)
	}
}

func TestFinishTakesOneBumpFlagAtMostAndAsksNothingFirst(t *testing.T) {
	e, _ := bumpEnv(t)
	err := e.run(false, "", "finish", "--major", "--minor")
	if err == nil || !strings.Contains(err.Error(), "one of") || strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("err = %v", err)
	}
	if len(e.calls) != 0 {
		t.Errorf("a bad call must not reach the API: %v", e.calls)
	}
}

func TestFinishMergesNothingWhenTheLabelCannotBeWritten(t *testing.T) {
	e, _ := bumpEnv(t)
	e.postPages["repos/acme/gh-mate/issues/7/labels"] = "HTTP 500"
	err := e.run(false, "", "finish", "--minor")
	if err == nil || strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("err = %v", err)
	}
	if len(e.puts) != 0 {
		t.Errorf("a decision that could not be recorded must not be followed by a merge: %v", e.puts)
	}
}

func TestFinishRefusesABumpFlagOnAReleaseOrAHotfix(t *testing.T) {
	e, _ := releaseFinish(t)
	err := e.run(false, "", "finish", "--pr", "7", "--minor")
	if err == nil || !strings.Contains(err.Error(), "feature, bugfix or chore") || strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("err = %v", err)
	}
	if len(e.puts) != 0 || len(e.posts) != 0 {
		t.Errorf("nothing may change: puts %v, posts %v", e.puts, e.posts)
	}
}

func TestDryRunFinishSaysTheLabelItWouldWriteAndWritesNothing(t *testing.T) {
	e, _ := bumpEnv(t)
	out, err := dryRun(t, e, "finish", "--major")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Would label PR #7 bump/major")
	if len(e.posts) != 0 || len(e.puts) != 0 {
		t.Errorf("a dry run writes nothing: %v %v", e.posts, e.puts)
	}
	e, _ = bumpEnv(t)
	out, err = dryRun(t, e, "finish")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Release impact: minor (the default of a feature branch")
}
