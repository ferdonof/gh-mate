// Package gitops runs the few git commands gh mate needs. Every branch name is
// checked against a strict pattern before it reaches git, git is started
// without a shell, and "--" is used wherever git accepts it.
package gitops

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]*$`)

func validBranch(b string) error {
	if !branchPattern.MatchString(b) || strings.Contains(b, "..") || strings.Contains(b, "//") ||
		strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") {
		return fmt.Errorf("%q is not a branch name gh mate will pass to git", b)
	}
	return nil
}

func validBranches(bs ...string) error {
	for _, b := range bs {
		if err := validBranch(b); err != nil {
			return err
		}
	}
	return nil
}

// Repo is a clone on disk.
type Repo struct{ Dir string }

func (r Repo) run(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.Dir}, args...)...) // #nosec G204 -- every argument is a constant or a validated branch name, no shell
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Current is the checked-out branch, or "" on a detached HEAD.
func (r Repo) Current() (string, error) {
	out, err := r.run("branch", "--show-current")
	return strings.TrimSpace(out), err
}

// Root is the top directory of the working tree.
func (r Repo) Root() (string, error) {
	out, err := r.run("rev-parse", "--show-toplevel")
	return strings.TrimSuffix(out, "\n"), err
}

// HooksDir is where the clone's own hooks live. configured reports that
// core.hooksPath points somewhere else, which gh mate does not write to.
func (r Repo) HooksDir() (dir string, configured bool, err error) {
	_, err = r.run("config", "--get", "core.hooksPath")
	var ee *exec.ExitError
	switch {
	case err == nil:
		return "", true, nil
	case !errors.As(err, &ee) || ee.ExitCode() != 1:
		return "", false, err
	}
	out, err := r.run("rev-parse", "--git-common-dir")
	if err != nil {
		return "", false, err
	}
	common := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(common) {
		common = filepath.Join(r.Dir, common)
	}
	return filepath.Join(common, "hooks"), false, nil
}

// CreateRemote creates the branch on origin at the tip of origin's from. The
// empty lease makes git refuse if the branch exists, so it is never moved.
func (r Repo) CreateRemote(branch, from string) error {
	if err := validBranches(branch, from); err != nil {
		return err
	}
	if err := r.Fetch(from); err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	_, err := r.run("push", "--no-follow-tags", "--force-with-lease="+ref+":", "--", "origin", "refs/remotes/origin/"+from+":"+ref)
	return err
}

// CreateRemoteAt creates the branch on origin at the given commit, without
// touching the clone: no switch, no local branch. The empty lease makes git refuse
// if the branch exists, so it is never moved.
func (r Repo) CreateRemoteAt(branch, sha string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	if !hexPattern.MatchString(sha) {
		return fmt.Errorf("%q is not a full commit hash", sha)
	}
	ref := "refs/heads/" + branch
	_, err := r.run("push", "--no-follow-tags", "--force-with-lease="+ref+":", "--", "origin", sha+":"+ref)
	return err
}

// SetFileConfig sets a key in a git config file of the repository root.
func (r Repo) SetFileConfig(file, key, value string) error {
	if file != ".gh-mate" {
		return fmt.Errorf("%q is not a file gh mate configures", file)
	}
	if err := validBranch(value); err != nil {
		return err
	}
	_, err := r.run("config", "-f", file, "--", key, value)
	return err
}

// Clean fails when tracked files have uncommitted changes. Untracked files do
// not block a branch switch.
func (r Repo) Clean() error {
	out, err := r.run("status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "" {
		return errors.New("the working tree has uncommitted changes; commit or stash them first (gh mate never stashes for you)")
	}
	return nil
}

// Fetch updates origin/<branch>.
func (r Repo) Fetch(branch string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	_, err := r.run("fetch", "--quiet", "--no-tags", "--", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
	return err
}

// LocalExists reports whether the branch exists in the clone.
func (r Repo) LocalExists(branch string) (bool, error) {
	if err := validBranch(branch); err != nil {
		return false, err
	}
	cmd := exec.Command("git", "-C", r.Dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch) // #nosec G204 -- validated branch name, no shell
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return false, nil
	}
	return false, fmt.Errorf("looking for branch %q: %w", branch, err)
}

// RemoteExists asks origin whether it has the branch.
func (r Repo) RemoteExists(branch string) (bool, error) {
	if err := validBranch(branch); err != nil {
		return false, err
	}
	ref := "refs/heads/" + branch
	out, err := r.run("ls-remote", "--heads", "--", "origin", ref)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if _, name, ok := strings.Cut(line, "\t"); ok && name == ref {
			return true, nil
		}
	}
	return false, nil
}

// CreateFrom creates the branch at origin/<base> and switches to it, without
// tracking the base.
func (r Repo) CreateFrom(branch, base string) error {
	if err := validBranches(branch, base); err != nil {
		return err
	}
	_, err := r.run("switch", "--no-track", "-c", branch, "refs/remotes/origin/"+base)
	return err
}

// Switch checks out an existing local branch.
func (r Repo) Switch(branch string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	_, err := r.run("switch", branch)
	return err
}

// SwitchRemote creates a local branch that tracks origin/<branch>.
func (r Repo) SwitchRemote(branch string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	_, err := r.run("switch", "--track", "-c", branch, "refs/remotes/origin/"+branch)
	return err
}

// Ahead counts the commits the branch has that origin/<base> does not.
func (r Repo) Ahead(branch, base string) (int, error) {
	if err := validBranches(branch, base); err != nil {
		return 0, err
	}
	out, err := r.run("rev-list", "--count", "refs/remotes/origin/"+base+"..refs/heads/"+branch)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("unexpected rev-list output %q", out)
	}
	return n, nil
}

// Foreign counts the commits of the branch that origin/<other> has and
// origin/<base> lacks. remote looks at origin's copy of the branch.
func (r Repo) Foreign(branch string, remote bool, base, other string) (int, error) {
	if err := validBranches(branch, base); err != nil {
		return 0, err
	}
	if err := validBranch(other); err != nil {
		return 0, err
	}
	tip := "refs/heads/" + branch
	if remote {
		tip = "refs/remotes/origin/" + branch
	}
	count := func(without ...string) (int, error) {
		out, err := r.run(append([]string{"rev-list", "--count", tip}, without...)...)
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(out))
	}
	beyondBase, err := count("^refs/remotes/origin/" + base)
	if err != nil {
		return 0, err
	}
	own, err := count("^refs/remotes/origin/"+base, "^refs/remotes/origin/"+other)
	return beyondBase - own, err
}

// EmptyCommit commits nothing, so the branch differs from its base and GitHub
// accepts a PR for it. It honours the user's signing configuration.
func (r Repo) EmptyCommit(message string) error {
	_, err := r.run("commit", "--allow-empty", "-m", message)
	return err
}

// Push publishes the branch and sets its upstream. Pushing what is already
// there changes nothing.
func (r Repo) Push(branch string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	_, err := r.run("push", "--no-follow-tags", "--set-upstream", "--", "origin", "refs/heads/"+branch+":refs/heads/"+branch)
	return err
}

// FetchTag brings a tag from origin. It never moves a tag that already exists
// locally: if the two differ, the fetch fails.
func (r Repo) FetchTag(tag string) error {
	if err := validBranch(tag); err != nil {
		return err
	}
	_, err := r.run("fetch", "--no-tags", "--", "origin", "refs/tags/"+tag+":refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("%w\n(if a local tag %s points at another commit than origin's, git refuses to move it; compare with: git ls-remote --tags origin %s, and if origin is right run: git tag -d %s)", err, tag, tag, tag)
	}
	return nil
}

// TagCommit brings the tag from origin and returns the commit it points to: for an
// annotated tag the commit, not the tag object, which a branch cannot point to.
func (r Repo) TagCommit(tag string) (string, error) {
	if err := r.FetchTag(tag); err != nil {
		return "", err
	}
	return r.commit("refs/tags/" + tag)
}

var hexPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// CommitsSince lists the commits of the branch that the tag cannot reach, the
// ones gh mate's own "chore: start" commit aside. More than max is an error,
// never a truncated list.
func (r Repo) CommitsSince(tag, branch string, max int) ([]string, error) {
	if err := validBranches(tag, branch); err != nil {
		return nil, err
	}
	return r.commitsBetween(tag, "refs/heads/"+branch, max)
}

// CommitsSinceOrigin is CommitsSince for origin's copy of the branch, so a local
// one that is behind, or that another worktree holds, changes nothing.
func (r Repo) CommitsSinceOrigin(tag, branch string, max int) ([]string, error) {
	if err := validBranches(tag, branch); err != nil {
		return nil, err
	}
	return r.commitsBetween(tag, "refs/remotes/origin/"+branch, max)
}

func (r Repo) commitsBetween(tag, ref string, max int) ([]string, error) {
	out, err := r.run("rev-list", "--grep=^chore: start ", "--invert-grep", "--max-count="+strconv.Itoa(max+1),
		"refs/tags/"+tag+".."+ref)
	if err != nil {
		return nil, err
	}
	var commits []string
	for _, l := range strings.Fields(out) {
		if !hexPattern.MatchString(l) {
			return nil, fmt.Errorf("unexpected rev-list output %q", l)
		}
		commits = append(commits, l)
	}
	if len(commits) > max {
		return nil, fmt.Errorf("more than %d commits between %s and %s; gh mate will not guess a partial changelog", max, tag, strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/origin/"))
	}
	return commits, nil
}

var pathPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// Tracked reports whether git already tracks a file of the repository root.
func (r Repo) Tracked(path string) (bool, error) {
	if !pathPattern.MatchString(path) {
		return false, fmt.Errorf("%q is not a file gh mate will look up", path)
	}
	out, err := r.run("ls-files", "--", path)
	return strings.TrimSpace(out) != "", err
}

// CommitFile stages one file of the repository root and commits it.
func (r Repo) CommitFile(path, message string) error {
	if !pathPattern.MatchString(path) {
		return fmt.Errorf("%q is not a file gh mate will commit", path)
	}
	if _, err := r.run("add", "--", path); err != nil {
		return err
	}
	_, err := r.run("commit", "-m", message, "--", path)
	return err
}

// Discard throws away the staged and working-tree changes of one file of the
// repository root, so a failed commit leaves nothing behind. A file that is not
// in HEAD is removed.
func (r Repo) Discard(path string) error {
	if !pathPattern.MatchString(path) {
		return fmt.Errorf("%q is not a file gh mate will discard", path)
	}
	if _, err := r.run("cat-file", "-e", "HEAD:"+path); err != nil {
		if _, err := r.run("rm", "-q", "-f", "--cached", "--ignore-unmatch", "--", path); err != nil {
			return err
		}
		return os.Remove(filepath.Join(r.Dir, path))
	}
	_, err := r.run("restore", "--source=HEAD", "--staged", "--worktree", "--", path)
	return err
}

// FastForward brings the checked-out branch up to origin/<branch> and nothing
// else: a local commit that origin does not have is never rewritten or merged.
func (r Repo) FastForward(branch string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	if err := r.Fetch(branch); err != nil {
		return err
	}
	cur, err := r.run("branch", "--show-current")
	if err != nil {
		return err
	}
	if strings.TrimSpace(cur) != branch {
		return fmt.Errorf("%s is not the checked-out branch", branch)
	}
	_, err = r.run("merge", "--ff-only", "--quiet", "refs/remotes/origin/"+branch)
	return err
}

// DeleteLocal deletes a local branch, but only when its tip is expect, the
// head that was merged. A branch that moved holds work nobody published: it
// stays, and the error says so. A branch that is already gone is done.
func (r Repo) DeleteLocal(branch, expect string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	if !hexPattern.MatchString(expect) {
		return fmt.Errorf("%q is not a full commit hash", expect)
	}
	ok, err := r.LocalExists(branch)
	if err != nil || !ok {
		return err
	}
	tip, err := r.run("rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		return err
	}
	if strings.TrimSpace(tip) != expect {
		return fmt.Errorf("local branch %s has commits that were not merged; it was kept", branch)
	}
	// -D because after a squash the branch is not an ancestor of the target.
	_, err = r.run("branch", "-D", "--", branch)
	return err
}

// AheadBehind counts the commits the branch has that origin/<base> does not,
// and the other way round.
func (r Repo) AheadBehind(branch, base string) (ahead, behind int, err error) {
	if err := validBranches(branch, base); err != nil {
		return 0, 0, err
	}
	out, err := r.run("rev-list", "--left-right", "--count", "refs/heads/"+branch+"...refs/remotes/origin/"+base)
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("unexpected rev-list output %q", out)
	}
	if ahead, err = strconv.Atoi(f[0]); err != nil {
		return 0, 0, err
	}
	if behind, err = strconv.Atoi(f[1]); err != nil {
		return 0, 0, err
	}
	return ahead, behind, nil
}

// InProgress names the operation git is in the middle of, or "".
func (r Repo) InProgress() (string, error) {
	for _, s := range []struct{ path, name string }{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}} {
		out, err := r.run("rev-parse", "--git-path", s.path)
		if err != nil {
			return "", err
		}
		p := strings.TrimSpace(out)
		if !filepath.IsAbs(p) {
			p = filepath.Join(r.Dir, p)
		}
		_, err = os.Stat(p)
		switch {
		case err == nil:
			return s.name, nil
		case !errors.Is(err, os.ErrNotExist):
			return "", err
		}
	}
	return "", nil
}

func (r Repo) commit(ref string) (string, error) {
	out, err := r.run("rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if !hexPattern.MatchString(sha) {
		return "", fmt.Errorf("unexpected rev-parse output %q", out)
	}
	return sha, nil
}

// Tip is the commit of a local branch.
func (r Repo) Tip(branch string) (string, error) {
	if err := validBranch(branch); err != nil {
		return "", err
	}
	return r.commit("refs/heads/" + branch)
}

// RemoteTip is the commit of origin/<branch> as of the last fetch.
func (r Repo) RemoteTip(branch string) (string, error) {
	if err := validBranch(branch); err != nil {
		return "", err
	}
	return r.commit("refs/remotes/origin/" + branch)
}

// IsAncestor reports whether the history of commit b contains commit a. A commit
// the clone does not have is an error, never a "yes".
func (r Repo) IsAncestor(a, b string) (bool, error) {
	if !hexPattern.MatchString(a) || !hexPattern.MatchString(b) {
		return false, fmt.Errorf("%q and %q must be full commit hashes", a, b)
	}
	cmd := exec.Command("git", "-C", r.Dir, "merge-base", "--is-ancestor", a, b) // #nosec G204 -- full commit hashes, no shell
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return false, nil
	}
	return false, fmt.Errorf("comparing %s with %s: %w", a, b, err)
}

// Rebase replays the checked-out branch on origin/<base>. The user's
// configuration must not stash their work, move other branches along, or
// resolve a conflict by itself: a reused resolution is not one this command
// looked at.
func (r Repo) Rebase(base string) error {
	if err := validBranch(base); err != nil {
		return err
	}
	_, err := r.run("-c", "rebase.updateRefs=false", "-c", "rebase.autoStash=false", "-c", "rerere.enabled=false",
		"rebase", "--merge", "--reapply-cherry-picks", "refs/remotes/origin/"+base)
	return err
}

// Merge merges origin/<base> into the checked-out branch.
func (r Repo) Merge(base, message string) error {
	if err := validBranch(base); err != nil {
		return err
	}
	_, err := r.run("-c", "merge.autoStash=false", "-c", "rerere.enabled=false", "merge", "--no-ff", "--no-edit", "-m", message, "refs/remotes/origin/"+base)
	return err
}

// Conflicted lists the files a stopped rebase or merge left unresolved.
func (r Repo) Conflicted() ([]string, error) {
	out, err := r.run("diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			files = append(files, l)
		}
	}
	return files, nil
}

// Abort goes back to before the rebase or the merge that stopped, as
// InProgress names it; nothing was committed by either.
func (r Repo) Abort(operation string) error {
	if operation != "rebase" && operation != "merge" {
		return fmt.Errorf("cannot abort %q", operation)
	}
	_, err := r.run(operation, "--abort")
	return err
}

// ResolveWithTarget finishes a stopped merge by taking file as origin's branch
// has it, which is the side being merged in. The file is a name the program
// chose, never one that came from outside.
func (r Repo) ResolveWithTarget(file string) error {
	if file != "CHANGELOG.md" {
		return fmt.Errorf("refusing to resolve %q by taking the other side", file)
	}
	if _, err := r.run("checkout", "--theirs", "--", file); err != nil {
		return err
	}
	if _, err := r.run("add", "--", file); err != nil {
		return err
	}
	_, err := r.run("commit", "--no-edit")
	return err
}

// PushRewritten force pushes a rewritten branch to its own name, and only while
// origin still has the commit that was seen: anybody's later push is kept.
func (r Repo) PushRewritten(branch, seen string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	if !hexPattern.MatchString(seen) {
		return fmt.Errorf("%q is not a full commit hash", seen)
	}
	ref := "refs/heads/" + branch
	_, err := r.run("push", "--no-follow-tags", "--force-with-lease="+ref+":"+seen, "--", "origin", ref+":"+ref)
	return err
}

// LocalBranches lists the branches of the clone.
func (r Repo) LocalBranches() ([]string, error) {
	out, err := r.run("for-each-ref", "--format=%(refname)", "refs/heads")
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, ref := range strings.Fields(out) {
		branches = append(branches, strings.TrimPrefix(ref, "refs/heads/"))
	}
	return branches, nil
}

// HasMerges reports whether the branch has merge commits origin/<base> does not.
// A rebase would drop them, with whatever was resolved or added inside.
func (r Repo) HasMerges(branch, base string) (bool, error) {
	if err := validBranches(branch, base); err != nil {
		return false, err
	}
	out, err := r.run("rev-list", "--merges", "--max-count=1", "refs/remotes/origin/"+base+"..refs/heads/"+branch)
	return strings.TrimSpace(out) != "", err
}

// DeleteRemote deletes the branch on origin, but only while it is still at the
// commit that was seen. A branch that is already gone is done.
func (r Repo) DeleteRemote(branch, seen string) error {
	if err := validBranch(branch); err != nil {
		return err
	}
	if !hexPattern.MatchString(seen) {
		return fmt.Errorf("%q is not a full commit hash", seen)
	}
	ref := "refs/heads/" + branch
	_, err := r.run("push", "--no-follow-tags", "--force-with-lease="+ref+":"+seen, "--", "origin", ":"+ref)
	if err != nil {
		if there, lookErr := r.RemoteExists(branch); lookErr == nil && !there {
			return nil
		}
	}
	return err
}

// HeldBy returns the path of the worktree that has the branch checked out, or
// "" when none does, so a command can say where the branch is. It does not tell
// the current worktree from the others: callers ask only about a branch this one
// is not on.
func (r Repo) HeldBy(branch string) (string, error) {
	if err := validBranch(branch); err != nil {
		return "", err
	}
	out, err := r.run("worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	path := ""
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
		case line == "branch refs/heads/"+branch:
			return path, nil
		}
	}
	return "", nil
}
