package cmd

import (
	"strings"
	"testing"
)

func templateAt(path string) string { return "repos/acme/gh-mate/contents/" + path + "?ref=develop" }

func TestStartUsesThePullRequestTemplateOfTheTarget(t *testing.T) {
	for _, path := range []string{".github/pull_request_template.md", "PULL_REQUEST_TEMPLATE.md", "docs/pull_request_template.md"} {
		e := newStartEnv(t)
		e.serve("feature/login")
		e.postPages[pullsPost] = prJSON(9, "feature/login", "develop")
		e.pages[templateAt(path)] = base64File("## What changes\n")
		if err := e.run(false, "", "start", "feature", "login"); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(e.posts, "\n"); !strings.Contains(got, `"body":"## What changes\n"`) {
			t.Errorf("%s: %s", path, got)
		}
	}
}

func TestStartStopsBeforeWritingWhenTheTemplateCannotBeRead(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/login")
	e.pages[templateAt(".github/pull_request_template.md")] = "HTTP 500"
	before := gitIn(t, e.dir, "for-each-ref")
	if err := e.run(false, "", "start", "feature", "login"); err == nil || len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
		t.Errorf("err=%v posts=%v", err, e.posts)
	}
}

func TestStartRefusesToResumeABranchCreatedFromTheOtherBase(t *testing.T) {
	for name, tc := range map[string]struct {
		branch, from, ahead string
		args                []string
	}{
		"hotfix from develop": {"hotfix/crash", "develop", "develop", []string{"start", "hotfix", "crash", "--branch-only"}},
		"feature from main":   {"feature/login", "main", "main", []string{"start", "feature", "login", "--branch-only"}},
		"dry run":             {"hotfix/crash", "develop", "develop", []string{"start", "hotfix", "crash", "--branch-only", "--dry-run"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newStartEnv(t)
			e.pages[cfgDevelop] = "HTTP 404"
			e.serverCommit(t, tc.ahead, "only-here.txt", "x")
			gitIn(t, e.dir, "fetch", "-q", "origin")
			gitIn(t, e.dir, "switch", "-q", "-C", tc.ahead, "origin/"+tc.ahead)
			e.workBranch(t, tc.branch, tc.from)
			gitIn(t, e.dir, "switch", "-q", "develop")
			err := e.run(false, "", tc.args...)
			if err == nil || !strings.Contains(err.Error(), "was not created from") {
				t.Errorf("err=%v\n%s", err, e.out)
			}
			if err != nil && !strings.Contains(err.Error(), "the local copy") {
				t.Errorf("the error does not say that the local copy is the one: %v", err)
			}
			if got := gitIn(t, e.dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "develop" {
				t.Errorf("on %s: nothing may change", got)
			}
		})
	}
}

func TestStartResumesABranchCreatedFromItsOwnBase(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	e.serverCommit(t, "develop", "only-develop.txt", "x")
	e.workBranch(t, "hotfix/crash", "main")
	gitIn(t, e.dir, "switch", "-q", "develop")
	if err := e.run(false, "", "start", "hotfix", "crash", "--branch-only"); err != nil {
		t.Fatal(err)
	}
}

// gh mate update merges main into a release: that is not a wrong base.
func TestStartResumesAReleaseThatHasMainMergedIn(t *testing.T) {
	e, _ := releaseWithHistory(t)
	e.serverCommit(t, "main", "hotfixed.txt", "x")
	gitIn(t, e.dir, "fetch", "-q", "origin")
	gitIn(t, e.dir, "switch", "-q", "-c", "release/billing-1.0.1", "origin/develop")
	gitIn(t, e.dir, "merge", "-q", "--no-ff", "-m", "merge main", "origin/main")
	gitIn(t, e.dir, "switch", "-q", "develop")
	e.pages[e.prList("release/billing-1.0.1")] = "[]"
	if err := e.run(false, "", "start", "release", "billing", "patch", "--dry-run"); err != nil {
		t.Fatal(err)
	}
}

// The clone's copy may be clean while origin's carries the other base.
func TestStartLooksAtTheCopyOnOriginTooForTheWrongBase(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	e.serverCommit(t, "develop", "only-develop.txt", "x")
	e.workBranch(t, "hotfix/crash", "main")
	gitIn(t, e.dir, "fetch", "-q", "origin")
	gitIn(t, e.dir, "switch", "-q", "--detach", "hotfix/crash")
	gitIn(t, e.dir, "merge", "-q", "--no-ff", "-m", "merge develop", "origin/develop")
	gitIn(t, e.dir, "push", "-q", "origin", "HEAD:hotfix/crash")
	gitIn(t, e.dir, "switch", "-q", "develop")
	err := e.run(false, "", "start", "hotfix", "crash", "--branch-only")
	if err == nil || !strings.Contains(err.Error(), "was not created from") {
		t.Errorf("err = %v", err)
	}
	// It says which copy carries them, so it is clear what to recreate.
	if err != nil && !strings.Contains(err.Error(), "the copy on origin") {
		t.Errorf("the error does not say that origin's copy is the one: %v", err)
	}
}
