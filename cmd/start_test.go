package cmd

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gh-mate/internal/account"
)

// startEnv is an env whose clone has a REAL bare repository as origin, so the
// git side of `gh mate start` runs for real. The origin the registration check
// sees is the GitHub one, injected.
type startEnv struct {
	*env
	bare string
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newStartEnv(t *testing.T) *startEnv {
	t.Helper()
	// Hermetic: the user's own git configuration (signing, hooks, aliases) must
	// not leak into the tests.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	seed := filepath.Join(root, "seed")
	clone := filepath.Join(root, "clone")
	gitIn(t, root, "init", "-q", "--bare", "-b", "develop", bare)
	gitIn(t, root, "init", "-q", "-b", "develop", seed)
	gitIn(t, seed, "config", "user.name", "t")
	gitIn(t, seed, "config", "user.email", "t@example.com")
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, seed, "add", ".")
	gitIn(t, seed, "commit", "-q", "-m", "init")
	gitIn(t, seed, "branch", "main")
	gitIn(t, seed, "remote", "add", "origin", bare)
	gitIn(t, seed, "push", "-q", "origin", "develop", "main")
	gitIn(t, root, "clone", "-q", bare, clone)
	gitIn(t, clone, "config", "user.name", "t")
	gitIn(t, clone, "config", "user.email", "t@example.com")

	e := &env{dir: clone, active: "alice", out: nil, errOut: nil,
		pages: map[string]string{}, postPages: map[string]string{},
		origin: func(string) (account.Remote, error) {
			return account.Remote{Host: "github.com", Owner: "acme", Repo: "gh-mate"}, nil
		}}
	e.out, e.errOut = &bytes.Buffer{}, &bytes.Buffer{}
	if err := account.Save(clone, account.Binding{Host: "github.com", Login: "alice", Repo: "acme/gh-mate"}); err != nil {
		t.Fatal(err)
	}
	return &startEnv{env: e, bare: bare}
}

func (e *startEnv) prList(branch string) string {
	q := url.Values{"head": {"acme:" + branch}, "state": {"open"}, "per_page": {"100"}}
	return "repos/acme/gh-mate/pulls?" + q.Encode()
}

func prJSON(number int, head, base string) string {
	return fmt.Sprintf(`{"number":%d,"state":"open","html_url":"https://github.com/acme/gh-mate/pull/%d","head":{"ref":%q},"base":{"ref":%q},"labels":[]}`, number, number, head, base)
}

// serve answers the reads of a start of branch with no PR yet and no .gh-mate.
func (e *startEnv) serve(branch string) {
	e.pages[cfgDevelop] = "HTTP 404"
	e.pages[e.prList(branch)] = "[]"
}

func (e *startEnv) remoteHas(t *testing.T, branch string) bool {
	t.Helper()
	return gitIn(t, e.bare, "branch", "--list", branch) != ""
}

func (e *startEnv) commitsAhead(t *testing.T, branch, base string) string {
	t.Helper()
	return gitIn(t, e.dir, "rev-list", "--count", "origin/"+base+".."+branch)
}

func TestStartFeatureCreatesBranchCommitPushAndDraftPR(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/proj-31-login")
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, "feature/proj-31-login", "develop")

	if err := e.run(false, "", "start", "feature/proj", "31", "login"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "feature/proj-31-login" {
		t.Errorf("current branch = %q", got)
	}
	if !e.remoteHas(t, "feature/proj-31-login") || e.commitsAhead(t, "feature/proj-31-login", "develop") != "1" {
		t.Error("the branch must be pushed with exactly one empty commit")
	}
	if msg := gitIn(t, e.dir, "log", "-1", "--format=%s"); msg != "chore: start feature/proj-31-login" {
		t.Errorf("commit = %q", msg)
	}
	if len(e.posts) != 1 || !strings.Contains(e.posts[0], `"draft":true`) || !strings.Contains(e.posts[0], `"base":"develop"`) ||
		!strings.Contains(e.posts[0], `"head":"feature/proj-31-login"`) || !strings.Contains(e.posts[0], `"title":"Proj 31 login"`) {
		t.Errorf("posts = %v", e.posts)
	}
	out := e.out.String()
	if !strings.Contains(out, "feature/proj-31-login") || !strings.Contains(out, "https://github.com/acme/gh-mate/pull/9") {
		t.Errorf("output = %q", out)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/proj-31-login")
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, "feature/proj-31-login", "develop")
	if err := e.run(false, "", "start", "feature/proj", "31", "login"); err != nil {
		t.Fatal(err)
	}
	tip := gitIn(t, e.dir, "rev-parse", "HEAD")

	e.pages[e.prList("feature/proj-31-login")] = "[" + prJSON(9, "feature/proj-31-login", "develop") + "]"
	e.posts = nil
	gitIn(t, e.dir, "switch", "-q", "develop")
	if err := e.run(false, "", "start", "feature/proj", "31", "login"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 0 {
		t.Errorf("an existing PR must not be created again: %v", e.posts)
	}
	if got := gitIn(t, e.dir, "rev-parse", "HEAD"); got != tip || e.commitsAhead(t, "feature/proj-31-login", "develop") != "1" {
		t.Error("running start again must not add commits")
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "feature/proj-31-login" {
		t.Errorf("start must leave the user on the branch, on %q", got)
	}
	if !strings.Contains(e.out.String(), "pull/9") {
		t.Errorf("output = %q", e.out)
	}
}

func TestStartResumesWhenCreatingThePRFailed(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/bump-deps")
	e.postPages["repos/acme/gh-mate/pulls"] = "HTTP 500"
	if err := e.run(false, "", "start", "chore", "bump-deps"); err == nil {
		t.Fatal("a failed PR creation must be an error")
	}
	if !e.remoteHas(t, "chore/bump-deps") {
		t.Fatal("the branch stays pushed when the PR fails (design §6)")
	}
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(4, "chore/bump-deps", "develop")
	e.posts = nil
	if err := e.run(false, "", "start", "chore", "bump-deps"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 1 || e.commitsAhead(t, "chore/bump-deps", "develop") != "1" {
		t.Errorf("only the PR is created on the second run: posts=%v ahead=%s", e.posts, e.commitsAhead(t, "chore/bump-deps", "develop"))
	}
}

func TestStartAddsTheEmptyCommitWhenTheBranchHasNone(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/x")
	gitIn(t, e.dir, "switch", "-q", "-c", "chore/x", "origin/develop") // a start that died before its commit
	gitIn(t, e.dir, "switch", "-q", "develop")
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(5, "chore/x", "develop")
	if err := e.run(false, "", "start", "chore", "x"); err != nil {
		t.Fatal(err)
	}
	if e.commitsAhead(t, "chore/x", "develop") != "1" {
		t.Error("GitHub rejects a PR without commits: start must add the empty commit")
	}
}

func TestStartRefusesADirtyTreeAndChangesNothing(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/x")
	if err := os.WriteFile(filepath.Join(e.dir, "a.txt"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := e.run(false, "", "start", "chore", "x")
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("err = %v", err)
	}
	if e.remoteHas(t, "chore/x") || len(e.posts) != 0 || gitIn(t, e.dir, "branch", "--show-current") != "develop" {
		t.Error("nothing may change when the tree is dirty")
	}
}

func TestStartRejectsBadInputBeforeTouchingGitOrTheAPI(t *testing.T) {
	cases := [][]string{
		{"start"},
		{"start", "feature"},
		{"start", "feature", "!!!"}, // names nothing
		{"start", "feature", "x", "--jira", "P-1"}, // the flag is gone
		{"start", "release", "patch", "--branch-only"},
		{"start", "automated", "x"},
		{"start", "nope", "x"},
		{"start", "chore", "x", "--title", "bad\x1b[2J"},
	}
	for _, args := range cases {
		e := newStartEnv(t)
		e.pages[cfgDevelop] = "HTTP 404"
		before := gitIn(t, e.dir, "for-each-ref")
		if err := e.run(false, "", args...); err == nil {
			t.Errorf("%v: expected an error", args)
		}
		if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
			t.Errorf("%v: nothing may change", args)
		}
	}
}

func TestStartStopsWhenThePRTargetsAnotherBranch(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	e.pages[e.prList("chore/x")] = "[" + prJSON(2, "chore/x", "main") + "]"
	err := e.run(false, "", "start", "chore", "x")
	if err == nil || !strings.Contains(err.Error(), "targets") {
		t.Errorf("err = %v", err)
	}
	if len(e.posts) != 0 {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestStartHotfixBranchesFromMainAndLabelsThePR(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgMain] = "HTTP 404"
	e.serve("hotfix/ops-9-crash")
	e.pages["repos/acme/gh-mate/git/matching-refs/tags/"] = `[]`
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(6, "hotfix/ops-9-crash", "main")
	e.postPages["repos/acme/gh-mate/issues/6/labels"] = `[]`
	if err := e.run(false, "", "start", "hotfix", "ops", "9", "crash"); err != nil {
		t.Fatal(err)
	}
	if e.commitsAhead(t, "hotfix/ops-9-crash", "main") != "1" {
		t.Error("a hotfix is cut from main")
	}
	if len(e.posts) != 2 || !strings.Contains(e.posts[0], `"base":"main"`) ||
		e.posts[1] != `repos/acme/gh-mate/issues/6/labels {"labels":["release-type/patch"]}` {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestStartReleaseComputesTheVersionFromTheTags(t *testing.T) {
	e, _ := releaseWithHistory(t)
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	if !e.remoteHas(t, "release/billing-1.1.0") {
		t.Error("the release branch is cut from develop and pushed")
	}
	if len(e.posts) != 2 || !strings.Contains(e.posts[0], `"base":"main"`) || !strings.Contains(e.posts[0], `"title":"release: billing 1.1.0"`) ||
		!strings.Contains(e.posts[1], `"release-type/minor"`) {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestStartReleaseWithoutATagStopsBeforeCreatingAnything(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = base64File("[services]\n    list = billing\n")
	e.pages["repos/acme/gh-mate/git/matching-refs/tags/billing/"] = `[]`
	before := gitIn(t, e.dir, "for-each-ref")
	if err := e.run(false, "", "start", "release", "billing", "minor"); err == nil || !strings.Contains(err.Error(), "no tag yet") {
		t.Errorf("err = %v", err)
	}
	if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
		t.Error("nothing may change")
	}
}

func TestStartFailsClosedWhenTheConfigCannotBeRead(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 500"
	if err := e.run(false, "", "start", "chore", "x"); err == nil {
		t.Error("a failing API read must not look like 'no .gh-mate'")
	}
	if e.remoteHas(t, "chore/x") {
		t.Error("nothing may be pushed")
	}
}

func TestStartRefusesToRunUnregistered(t *testing.T) {
	e := newStartEnv(t)
	gitIn(t, e.dir, "config", "--local", "--unset-all", "gh-mate.login")
	if err := e.run(false, "", "start", "chore", "x"); err == nil || !strings.Contains(err.Error(), "gh mate init") {
		t.Errorf("err = %v", err)
	}
}

func TestStartExplainsAPushFailure(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/x")
	if err := os.RemoveAll(e.bare); err != nil { // the remote vanishes after the fetch would have worked
		t.Fatal(err)
	}
	err := e.run(false, "", "start", "chore", "x")
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(e.posts) != 0 {
		t.Errorf("no PR may be opened when git cannot reach origin: %v", e.posts)
	}
}

func TestStartExplainsThatGitUsesItsOwnCredentials(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/x")
	// Fetch works (origin is fine) but the push is refused by a hook.
	hook := filepath.Join(e.bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho denied >&2\nexit 1\n"), 0o700); err != nil { // #nosec G306 -- test hook
		t.Fatal(err)
	}
	err := e.run(false, "", "start", "chore", "x")
	if err == nil || !strings.Contains(err.Error(), "gh auth setup-git") {
		t.Fatalf("err = %v", err)
	}
	if len(e.posts) != 0 {
		t.Errorf("posts = %v", e.posts)
	}
}

// releaseWithHistory prepares a clone whose develop has three commits after the
// tag billing/1.0.0, and the API answers that go with them.
func releaseWithHistory(t *testing.T) (*startEnv, []string) {
	e := newStartEnv(t)
	e.now = func() time.Time { return time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC) }
	base := gitIn(t, e.dir, "rev-parse", "HEAD")
	gitIn(t, e.dir, "tag", "billing/1.0.0", base)
	gitIn(t, e.dir, "push", "-q", "origin", "billing/1.0.0")
	gitIn(t, e.dir, "tag", "-d", "billing/1.0.0")
	var shas []string
	for _, msg := range []string{"feat(PROJ-31): login (#12)", "chore: bump deps (#14)", "direct push"} {
		gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", msg)
		shas = append(shas, gitIn(t, e.dir, "rev-parse", "HEAD"))
	}
	gitIn(t, e.dir, "push", "-q", "origin", "develop")

	e.pages[cfgDevelop] = base64File("[services]\n    list = billing\n")
	e.pages["repos/acme/gh-mate/git/matching-refs/tags/billing/"] = `[{"ref":"refs/tags/billing/1.0.0","object":{"sha":"` + base + `","type":"commit"}}]`
	pulls := func(sha string) string { return "repos/acme/gh-mate/commits/" + sha + "/pulls?per_page=100" }
	merged := func(n int, title, head, base string) string {
		return fmt.Sprintf(`{"number":%d,"title":%q,"state":"closed","merged_at":"2026-12-01T00:00:00Z","head":{"ref":%q},"base":{"ref":%q}}`, n, title, head, base)
	}
	e.pages[pulls(shas[0])] = "[" + merged(12, "feat(PROJ-31): login", "feature/proj-31-login", "develop") + "]"
	e.pages[pulls(shas[1])] = "[" + merged(14, "chore: bump deps", "chore/bump-deps", "develop") + "," + merged(15, "chore: sync", "automated/sync-x-1.0.0", "develop") + "," + merged(16, "fix: urgent", "hotfix/ops-1-urgent", "main") + "]"
	e.pages[pulls(shas[2])] = "[]"
	e.pages[e.prList("release/billing-1.1.0")] = "[]"
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(8, "release/billing-1.1.0", "main")
	e.postPages["repos/acme/gh-mate/issues/8/labels"] = `[]`
	return e, shas
}

func TestStartReleaseWritesTheChangelogFromThePRsInTheRelease(t *testing.T) {
	e, _ := releaseWithHistory(t)
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	doc := gitIn(t, e.bare, "show", "release/billing-1.1.0:CHANGELOG.md")
	for _, want := range []string{"# Changelog", "## billing 1.1.0 - 2026-12-06", "### Features", "- feature/proj-31-login (#12)", "### Other", "- chore/bump-deps (#14)"} {
		if !strings.Contains(doc, want) {
			t.Errorf("CHANGELOG.md lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "sync") || strings.Contains(doc, "#15") || strings.Contains(doc, "#16") {
		t.Errorf("a sync PR is not a change:\n%s", doc)
	}
	if e.commitsAhead(t, "release/billing-1.1.0", "develop") != "2" {
		t.Errorf("expected the start commit and the changelog commit, got %s", e.commitsAhead(t, "release/billing-1.1.0", "develop"))
	}
	if !strings.Contains(e.errOut.String(), "1 commit") || !strings.Contains(e.errOut.String(), "no pull request") {
		t.Errorf("a commit with no PR must be reported, not hidden: %q", e.errOut)
	}
}

func TestStartReleaseDoesNotRewriteAnExistingSection(t *testing.T) {
	e, _ := releaseWithHistory(t)
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	tip := gitIn(t, e.dir, "rev-parse", "HEAD")
	e.pages[e.prList("release/billing-1.1.0")] = "[" + prJSON(8, "release/billing-1.1.0", "main") + "]"
	e.posts = nil
	gitIn(t, e.dir, "switch", "-q", "develop")
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "rev-parse", "HEAD"); got != tip {
		t.Error("running start again must not add another changelog commit")
	}
}

func TestStartReleaseNeverWritesThroughASymlink(t *testing.T) {
	e, _ := releaseWithHistory(t)
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.dir, "CHANGELOG.md")); err != nil {
		t.Fatal(err)
	}
	err := e.run(false, "", "start", "release", "billing", "minor")
	if err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "precious" {
		t.Errorf("the file behind the symlink was overwritten: %q", got)
	}
}

func TestStartReleaseRerunCommitsAChangelogLeftBehindByAFailedCommit(t *testing.T) {
	e, _ := releaseWithHistory(t)
	hook := filepath.Join(e.dir, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n! git diff --cached --name-only | grep -q CHANGELOG.md\n"), 0o755); err != nil { // #nosec G306 -- test hook
		t.Fatal(err)
	}
	if err := e.run(false, "", "start", "release", "billing", "minor"); err == nil {
		t.Fatal("the failing commit hook must fail start")
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	e.posts = nil
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatalf("the rerun must finish the job: %v", err)
	}
	if !strings.Contains(gitIn(t, e.bare, "show", "release/billing-1.1.0:CHANGELOG.md"), "billing 1.1.0") {
		t.Error("the rerun must commit and push the changelog")
	}
	if out := gitIn(t, e.dir, "status", "--porcelain"); out != "" {
		t.Errorf("the worktree must be clean after the rerun: %q", out)
	}
}

func TestStartBranchOnlyStaysLocalAndALaterStartOpensThePR(t *testing.T) {
	e := newStartEnv(t)
	const branch = "feature/crear-sistema-login"
	e.serve(branch)
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, branch, "develop")

	if err := e.run(false, "", "start", "feature/crear", "sistema", "login", "--branch-only"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != branch {
		t.Fatalf("current branch = %q", got)
	}
	if len(e.posts) != 0 || e.remoteHas(t, branch) || e.commitsAhead(t, branch, "develop") != "0" {
		t.Errorf("nothing may leave the clone or be committed: posts=%v", e.posts)
	}
	if !strings.Contains(e.out.String(), "without --branch-only") {
		t.Errorf("out = %q", e.out)
	}

	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "my work")
	if err := e.run(false, "", "start", "feature/crear sistema login"); err != nil {
		t.Fatal(err)
	}
	if !e.remoteHas(t, branch) || e.commitsAhead(t, branch, "develop") != "1" {
		t.Error("the user's commit is published, with no empty one added")
	}
	if len(e.posts) != 1 || !strings.Contains(e.posts[0], `"title":"Crear sistema login"`) || !strings.Contains(e.posts[0], `"draft":true`) {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestStartRefusesABranchHeldByAnotherWorktreeBeforeChangingAnything(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/create-login")
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, e.dir, "worktree", "add", "-q", "-b", "feature/create-login", other, "origin/develop")

	err := e.run(false, "", "start", "feature", "create login")
	if err == nil || !strings.Contains(err.Error(), "another worktree") || !strings.Contains(err.Error(), other) {
		t.Fatalf("it must name the branch's worktree %s: %v", other, err)
	}
	if strings.Contains(err.Error(), "fatal:") {
		t.Errorf("git's own message must not leak: %v", err)
	}
	if e.remoteHas(t, "feature/create-login") || len(e.posts) != 0 || gitIn(t, e.dir, "branch", "--show-current") != "develop" {
		t.Error("nothing may change when the branch is held elsewhere")
	}
}

// A new branch starts from origin's base, not from a local copy that is behind
// and held by another worktree.
func TestStartBranchesFromOriginsBaseEvenWhenTheLocalOneIsBehindAndHeldElsewhere(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/x")
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, "chore/x", "develop")
	theirs := e.serverCommit(t, "develop", "theirs.txt", "theirs")
	gitIn(t, e.dir, "switch", "-q", "-c", "scratch")
	gitIn(t, e.dir, "worktree", "add", "-q", filepath.Join(t.TempDir(), "other"), "develop")

	if err := e.run(false, "", "start", "chore", "x"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "rev-parse", "chore/x~1"); got != theirs {
		t.Errorf("the branch starts from %s, want origin's develop %s", got, theirs)
	}
}
