package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepos returns a clone whose origin is a bare repository holding develop.
func newRepos(t *testing.T) (clone, bare string) {
	t.Helper()
	root := t.TempDir()
	bare = filepath.Join(root, "remote.git")
	seed := filepath.Join(root, "seed")
	clone = filepath.Join(root, "clone")
	git(t, root, "init", "-q", "--bare", "-b", "develop", bare)
	git(t, root, "init", "-q", "-b", "develop", seed)
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-q", "-m", "init")
	git(t, seed, "remote", "add", "origin", bare)
	git(t, seed, "push", "-q", "origin", "develop")
	git(t, root, "clone", "-q", bare, clone)
	git(t, clone, "config", "user.name", "t")
	git(t, clone, "config", "user.email", "t@example.com")
	git(t, clone, "config", "commit.gpgsign", "false")
	return clone, bare
}

func TestNewBranchLifecycle(t *testing.T) {
	clone, bare := newRepos(t)
	r := Repo{Dir: clone}
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	if err := r.Fetch("develop"); err != nil {
		t.Fatal(err)
	}
	for _, where := range []func(string) (bool, error){r.LocalExists, r.RemoteExists} {
		if ok, err := where("feature/proj-1-x"); err != nil || ok {
			t.Fatalf("the branch must not exist yet: %v %v", ok, err)
		}
	}
	if err := r.CreateFrom("feature/proj-1-x", "develop"); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Ahead("feature/proj-1-x", "develop"); err != nil || n != 0 {
		t.Fatalf("ahead = %d %v", n, err)
	}
	if err := r.EmptyCommit("chore: start feature/proj-1-x"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Ahead("feature/proj-1-x", "develop"); n != 1 {
		t.Errorf("ahead = %d", n)
	}
	if err := r.Push("feature/proj-1-x"); err != nil {
		t.Fatal(err)
	}
	if err := r.Push("feature/proj-1-x"); err != nil {
		t.Errorf("pushing twice must be harmless: %v", err)
	}
	if ok, err := r.RemoteExists("feature/proj-1-x"); err != nil || !ok {
		t.Errorf("remote exists = %v %v", ok, err)
	}
	if got := git(t, bare, "log", "-1", "--format=%s", "feature/proj-1-x"); got != "chore: start feature/proj-1-x" {
		t.Errorf("remote tip = %q", got)
	}
	if up := git(t, clone, "rev-parse", "--abbrev-ref", "feature/proj-1-x@{upstream}"); up != "origin/feature/proj-1-x" {
		t.Errorf("upstream = %q", up)
	}
}

func TestResumeFromTheRemote(t *testing.T) {
	clone, bare := newRepos(t)
	other := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(bare), "clone", "-q", bare, other)
	git(t, other, "checkout", "-q", "-b", "feature/proj-2-y")
	git(t, other, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "work")
	git(t, other, "push", "-q", "origin", "feature/proj-2-y")

	r := Repo{Dir: clone}
	if ok, _ := r.LocalExists("feature/proj-2-y"); ok {
		t.Fatal("not local yet")
	}
	if ok, err := r.RemoteExists("feature/proj-2-y"); err != nil || !ok {
		t.Fatalf("remote exists = %v %v", ok, err)
	}
	if err := r.Fetch("feature/proj-2-y"); err != nil {
		t.Fatal(err)
	}
	if err := r.SwitchRemote("feature/proj-2-y"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, clone, "branch", "--show-current"); got != "feature/proj-2-y" {
		t.Errorf("current = %q", got)
	}
	if err := r.Switch("develop"); err != nil {
		t.Fatal(err)
	}
}

func TestCleanRefusesTrackedChangesButNotUntrackedFiles(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Clean(); err != nil {
		t.Errorf("an untracked file does not block a branch switch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(clone, "a.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Clean(); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("err = %v", err)
	}
}

func TestEveryMethodRefusesHostileBranchNames(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	before := git(t, clone, "for-each-ref")
	for _, b := range []string{"", "--force", "-x", "a b", "a..b", "a\nb", "x;rm", "a:b", "a^b", "a~b", "a?b", "a*b", "a[b", "a\\b", "@{u}", "/x", "x/", "x.lock", "a//b"} {
		calls := map[string]error{
			"Fetch":        r.Fetch(b),
			"CreateFrom":   r.CreateFrom(b, "develop"),
			"CreateFrom2":  r.CreateFrom("feature/ok", b),
			"Switch":       r.Switch(b),
			"SwitchRemote": r.SwitchRemote(b),
			"Push":         r.Push(b),
		}
		_, calls["LocalExists"] = r.LocalExists(b)
		_, calls["RemoteExists"] = r.RemoteExists(b)
		_, calls["Ahead"] = r.Ahead(b, "develop")
		_, calls["Ahead2"] = r.Ahead("develop", b)
		for name, err := range calls {
			if err == nil {
				t.Errorf("%s(%q): expected an error", name, b)
			}
		}
	}
	if after := git(t, clone, "for-each-ref"); after != before {
		t.Errorf("a refused call must change nothing:\n%s\n%s", before, after)
	}
}

func TestPushFailureIsAnError(t *testing.T) {
	clone, bare := newRepos(t)
	r := Repo{Dir: clone}
	if err := r.CreateFrom("feature/proj-3-z", "develop"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(bare); err != nil {
		t.Fatal(err)
	}
	if err := r.Push("feature/proj-3-z"); err == nil {
		t.Error("a failed push must be an error")
	}
}

func TestCommitsSinceATagAndFetchTag(t *testing.T) {
	clone, bare := newRepos(t)
	r := Repo{Dir: clone}
	base := git(t, clone, "rev-parse", "HEAD")
	git(t, clone, "tag", "svc/1.0.0", base)
	git(t, clone, "push", "-q", "origin", "svc/1.0.0")
	git(t, clone, "tag", "-d", "svc/1.0.0")

	if err := r.FetchTag("svc/1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := r.FetchTag("svc/1.0.0"); err != nil {
		t.Errorf("fetching the same tag twice is harmless: %v", err)
	}
	if err := r.CreateFrom("release/svc-1.1.0", "develop"); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, msg := range []string{"feat: one", "chore: start release/svc-1.1.0", "fix: two"} {
		git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", msg)
		if !strings.HasPrefix(msg, "chore: start ") {
			want = append([]string{git(t, clone, "rev-parse", "HEAD")}, want...)
		}
	}
	got, err := r.CommitsSince("svc/1.0.0", "release/svc-1.1.0", 10)
	if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, %v want %v (the start commit is not a change)", got, err, want)
	}
	if _, err := r.CommitsSince("svc/1.0.0", "release/svc-1.1.0", 1); err == nil {
		t.Error("more commits than the limit must be an error, never a truncated list")
	}
	if _, err := r.CommitsSince("svc/9.9.9", "release/svc-1.1.0", 10); err == nil {
		t.Error("a missing tag must be an error")
	}
	_ = bare
}

func TestTagAndFileArgumentsAreValidated(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	for _, b := range []string{"", "--x", "a b", "a..b", "x;rm", "@{u}"} {
		if err := r.FetchTag(b); err == nil {
			t.Errorf("FetchTag(%q)", b)
		}
		if _, err := r.CommitsSince(b, "develop", 5); err == nil {
			t.Errorf("CommitsSince(%q)", b)
		}
		if err := r.CommitFile(b, "m"); err == nil && b != "" {
			t.Errorf("CommitFile(%q)", b)
		}
	}
	if err := r.CommitFile("../x", "m"); err == nil {
		t.Error("a path outside the repository")
	}
}

func TestCommitFile(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	if err := os.WriteFile(filepath.Join(clone, "CHANGELOG.md"), []byte("# Changelog\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitFile("CHANGELOG.md", "docs: changelog"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, clone, "log", "-1", "--format=%s", "--name-only"); !strings.Contains(got, "docs: changelog") || !strings.Contains(got, "CHANGELOG.md") {
		t.Errorf("log = %q", got)
	}
}

func TestFetchTagRefusesToMoveALocalTagAndSaysWhy(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	base := git(t, clone, "rev-parse", "HEAD")
	git(t, clone, "tag", "svc/1.0.0", base)
	git(t, clone, "push", "-q", "origin", "svc/1.0.0")
	git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "later")
	git(t, clone, "tag", "-f", "svc/1.0.0") // the local tag now points elsewhere
	moved := git(t, clone, "rev-parse", "svc/1.0.0")

	err := r.FetchTag("svc/1.0.0")
	if err == nil || !strings.Contains(err.Error(), "git tag -d svc/1.0.0") {
		t.Fatalf("err = %v", err)
	}
	if got := git(t, clone, "rev-parse", "svc/1.0.0"); got != moved {
		t.Error("a local tag must never be moved")
	}
}

func TestDiscardRemovesANewFileAndRestoresATrackedOne(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	path := filepath.Join(clone, "CHANGELOG.md")
	if err := os.WriteFile(path, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "add", "CHANGELOG.md")
	if err := r.Discard("CHANGELOG.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("a file that is not in HEAD must be removed")
	}
	if got := git(t, clone, "status", "--porcelain"); got != "" {
		t.Errorf("status = %q", got)
	}
	if err := os.WriteFile(path, []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitFile("CHANGELOG.md", "docs: v1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "add", "CHANGELOG.md")
	if err := r.Discard("CHANGELOG.md"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "v1\n" {
		t.Errorf("content = %q", b)
	}
	if got := git(t, clone, "status", "--porcelain"); got != "" {
		t.Errorf("status = %q", got)
	}
	for _, bad := range []string{"", "-x", "../x", "a/b"} {
		if err := r.Discard(bad); err == nil {
			t.Errorf("Discard(%q) must fail", bad)
		}
	}
}

func TestFastForwardBringsTheTargetUpAndRefusesADivergence(t *testing.T) {
	clone, bare := newRepos(t)
	r := Repo{Dir: clone}
	other := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(bare), "clone", "-q", bare, other)
	git(t, other, "config", "user.name", "t")
	git(t, other, "config", "user.email", "t@example.com")
	git(t, other, "commit", "-q", "--allow-empty", "-m", "merged elsewhere")
	git(t, other, "push", "-q", "origin", "develop")
	want := git(t, other, "rev-parse", "HEAD")
	if err := r.FastForward("develop"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, clone, "rev-parse", "HEAD"); got != want {
		t.Errorf("HEAD = %s, want %s", got, want)
	}
	// A local commit that origin does not have must never be rewritten.
	git(t, clone, "commit", "-q", "--allow-empty", "-m", "local only")
	git(t, other, "commit", "-q", "--allow-empty", "-m", "remote only")
	git(t, other, "push", "-q", "origin", "develop")
	before := git(t, clone, "rev-parse", "HEAD")
	if err := r.FastForward("develop"); err == nil {
		t.Error("a diverged branch must not be fast-forwarded")
	}
	if got := git(t, clone, "rev-parse", "HEAD"); got != before {
		t.Error("a refused fast-forward must leave the branch alone")
	}
	if err := r.FastForward("--x"); err == nil {
		t.Error("a bad branch name")
	}
}

func TestDeleteLocalOnlyWhenTheTipIsTheMergedHead(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	git(t, clone, "switch", "-q", "-c", "feature/proj-1-x")
	git(t, clone, "commit", "-q", "--allow-empty", "-m", "work")
	tip := git(t, clone, "rev-parse", "HEAD")
	git(t, clone, "switch", "-q", "develop")
	git(t, clone, "branch", "feature/proj-2-y", tip)

	if err := r.DeleteLocal("feature/proj-1-x", oldHash); err == nil {
		t.Error("a branch that moved after the merged head holds unpublished work: it must stay")
	}
	if ok, _ := r.LocalExists("feature/proj-1-x"); !ok {
		t.Error("the branch must still exist")
	}
	if err := r.DeleteLocal("feature/proj-1-x", tip); err != nil {
		t.Fatal(err)
	}
	if ok, _ := r.LocalExists("feature/proj-1-x"); ok {
		t.Error("the branch must be gone")
	}
	if err := r.DeleteLocal("feature/proj-3-none", tip); err != nil {
		t.Errorf("a branch that is already gone is done: %v", err)
	}
	for _, bad := range [][2]string{{"--x", tip}, {"feature/a", ""}, {"feature/a", "abc"}} {
		if err := r.DeleteLocal(bad[0], bad[1]); err == nil {
			t.Errorf("DeleteLocal(%v) must fail", bad)
		}
	}
}

const oldHash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestAheadBehind(t *testing.T) {
	clone, bare := newRepos(t)
	r := Repo{Dir: clone}
	git(t, clone, "switch", "-q", "-c", "feature/proj-1-x")
	git(t, clone, "commit", "-q", "--allow-empty", "-m", "mine")
	git(t, clone, "commit", "-q", "--allow-empty", "-m", "mine 2")
	other := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(bare), "clone", "-q", bare, other)
	git(t, other, "config", "user.name", "t")
	git(t, other, "config", "user.email", "t@example.com")
	git(t, other, "commit", "-q", "--allow-empty", "-m", "theirs")
	git(t, other, "push", "-q", "origin", "develop")
	if err := r.Fetch("develop"); err != nil {
		t.Fatal(err)
	}
	ahead, behind, err := r.AheadBehind("feature/proj-1-x", "develop")
	if err != nil || ahead != 2 || behind != 1 {
		t.Errorf("ahead=%d behind=%d err=%v", ahead, behind, err)
	}
	if _, _, err := r.AheadBehind("--x", "develop"); err == nil {
		t.Error("a bad name")
	}
}

func TestHeldByNamesTheWorktreeThatHasTheBranch(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	other := filepath.Join(t.TempDir(), "other")
	git(t, clone, "worktree", "add", "-q", "-b", "feature/held", other, "develop")

	got, err := r.HeldBy("feature/held")
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(other)
	if err != nil {
		t.Fatal(err)
	}
	if gotReal, _ := filepath.EvalSymlinks(got); gotReal != want {
		t.Errorf("HeldBy = %q, want the worktree %q", got, want)
	}
	if free, err := r.HeldBy("feature/free"); err != nil || free != "" {
		t.Errorf("a branch no worktree has: %q, %v", free, err)
	}
	if _, err := r.HeldBy("--x"); err == nil {
		t.Error("a bad branch name")
	}
}

// The release reads origin's base, never a local copy that is behind (or that
// another worktree holds).
func TestCommitsSinceOriginIgnoresALocalBaseThatIsBehind(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	git(t, clone, "tag", "svc/1.0.0")
	git(t, clone, "push", "-q", "origin", "svc/1.0.0")
	git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "feat: one")
	one := git(t, clone, "rev-parse", "HEAD")
	git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "chore: start release/svc-1.1.0")
	git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "fix: two")
	two := git(t, clone, "rev-parse", "HEAD")
	git(t, clone, "push", "-q", "origin", "develop")
	git(t, clone, "reset", "-q", "--hard", "svc/1.0.0") // the local develop is behind

	got, err := r.CommitsSinceOrigin("svc/1.0.0", "develop", 10)
	if err != nil || strings.Join(got, ",") != two+","+one {
		t.Errorf("got %v, %v; want origin's commits %s, %s (the start commit aside)", got, err, two, one)
	}
	if local, _ := r.CommitsSince("svc/1.0.0", "develop", 10); len(local) != 0 {
		t.Errorf("the fixture must have a local develop that is behind: %v", local)
	}
	if _, err := r.CommitsSinceOrigin("svc/1.0.0", "develop", 1); err == nil {
		t.Error("more commits than the limit must be an error, never a truncated list")
	}
	for _, bad := range [][2]string{{"--x", "develop"}, {"svc/1.0.0", "--x"}, {"svc/9.9.9", "develop"}} {
		if _, err := r.CommitsSinceOrigin(bad[0], bad[1], 10); err == nil {
			t.Errorf("%v: expected an error", bad)
		}
	}
}

func TestTagCommitReadsTheCommitOfAnAnnotatedTagFromOrigin(t *testing.T) {
	clone, _ := newRepos(t)
	r := Repo{Dir: clone}
	base := git(t, clone, "rev-parse", "HEAD")
	git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "tag", "-a", "-m", "release", "svc/1.2.3", base)
	git(t, clone, "push", "-q", "origin", "svc/1.2.3")
	git(t, clone, "tag", "-d", "svc/1.2.3")

	got, err := r.TagCommit("svc/1.2.3")
	if err != nil || got != base {
		t.Errorf("the commit, not the tag object: %q %v (want %s)", got, err, base)
	}
	if _, err := r.TagCommit("svc/9.9.9"); err == nil {
		t.Error("a tag origin does not have is an error")
	}
	if _, err := r.TagCommit("--upload-pack=x"); err == nil {
		t.Error("an argument that looks like an option must be refused")
	}
}

func TestCreateRemoteAtPublishesTheCommitAndNeverMovesAnExistingBranch(t *testing.T) {
	clone, bare := newRepos(t)
	r := Repo{Dir: clone}
	base := git(t, clone, "rev-parse", "HEAD")
	before := git(t, clone, "branch", "--show-current")
	if err := r.CreateRemoteAt("support/1.2", base); err != nil {
		t.Fatal(err)
	}
	if got := git(t, bare, "rev-parse", "refs/heads/support/1.2"); got != base {
		t.Errorf("origin's branch = %s, want %s", got, base)
	}
	if git(t, clone, "branch", "--show-current") != before || git(t, clone, "branch", "--list", "support/1.2") != "" || git(t, clone, "status", "--porcelain") != "" {
		t.Error("the clone must not be touched: no switch, no local branch")
	}
	git(t, clone, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "later")
	if err := r.CreateRemoteAt("support/1.2", git(t, clone, "rev-parse", "HEAD")); err == nil {
		t.Error("a branch that exists is never moved")
	}
	if got := git(t, bare, "rev-parse", "refs/heads/support/1.2"); got != base {
		t.Error("the existing branch must stay where it was")
	}
	for _, bad := range []string{"--delete", "support/..", "not a sha"} {
		if err := r.CreateRemoteAt("support/1.3", bad); err == nil {
			t.Errorf("sha %q must be refused", bad)
		}
	}
	if err := r.CreateRemoteAt("--force", base); err == nil {
		t.Error("a branch that looks like an option must be refused")
	}
}
