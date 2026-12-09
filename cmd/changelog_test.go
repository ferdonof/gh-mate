package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gh-mate/internal/gitops"
)

const monorepoConfig = "[services]\n    list = billing mail\n[service \"billing\"]\n    path = services/billing\n[service \"mail\"]\n    path = services/mail\n"

func prFiles(n int) string {
	return fmt.Sprintf("repos/acme/gh-mate/pulls/%d/files?per_page=100&page=1", n)
}

// monorepoRelease is releaseWithHistory with a folder per service: #12 touches
// billing, #14 only mail, and the third commit is #17, which touches neither.
func monorepoRelease(t *testing.T) *startEnv {
	e, shas := releaseWithHistory(t)
	e.pages[cfgDevelop] = base64File(monorepoConfig)
	e.pages["repos/acme/gh-mate/commits/"+shas[2]+"/pulls?per_page=100"] =
		`[{"number":17,"state":"closed","merged_at":"2026-12-01T00:00:00Z","head":{"ref":"chore/readme"},"base":{"ref":"develop"}}]`
	e.pages[prFiles(12)] = `[{"filename":"services/billing/login.go"}]`
	e.pages[prFiles(14)] = `[{"filename":"services/mail/go.mod"}]`
	e.pages[prFiles(17)] = `[{"filename":"README.md"}]`
	return e
}

func TestStartReleaseListsThePRsOfTheServiceFolderAndThoseOfNoFolder(t *testing.T) {
	e := monorepoRelease(t)
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	doc := gitIn(t, e.bare, "show", "release/billing-1.1.0:CHANGELOG.md")
	if !strings.Contains(doc, "(#12)") || !strings.Contains(doc, "(#17)") || strings.Contains(doc, "(#14)") {
		t.Errorf("CHANGELOG.md:\n%s", doc)
	}
}

func TestStartReleaseWritesNoChangelogWhenTheFilesOfAPRCannotBeRead(t *testing.T) {
	e := monorepoRelease(t)
	e.pages[prFiles(14)] = "HTTP 500"
	if err := e.run(false, "", "start", "release", "billing", "minor"); err == nil || !strings.Contains(err.Error(), "#14") ||
		!strings.Contains(err.Error(), "nothing was added to CHANGELOG.md") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(e.dir, "CHANGELOG.md")); !os.IsNotExist(err) {
		t.Errorf("a partial changelog was written: %v", err)
	}
	for _, p := range e.posts {
		if strings.HasPrefix(p, pullsPost+" ") {
			t.Errorf("posts = %v", e.posts)
		}
	}
}

// Only the files of a PR get the explanation about the changelog; a failed
// search of the PRs of a commit is reported as it is.
func TestStartReleaseReportsAFailedSearchOfTheCommitsPRsAsItIs(t *testing.T) {
	e, shas := releaseWithHistory(t)
	e.pages["repos/acme/gh-mate/commits/"+shas[0]+"/pulls?per_page=100"] = "HTTP 500"
	err := e.run(false, "", "start", "release", "billing", "minor")
	if err == nil || !strings.Contains(err.Error(), "looking for the pull requests of commit") || strings.Contains(err.Error(), "nothing was added") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartFromASubfolderWritesTheChangelogOfTheRoot(t *testing.T) {
	e, _ := releaseWithHistory(t)
	root := e.dir
	e.dir = filepath.Join(root, "services", "billing")
	if err := os.MkdirAll(e.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gitIn(t, e.bare, "show", "release/billing-1.1.0:CHANGELOG.md"), "## billing 1.1.0") {
		t.Error("the changelog belongs to the repository root")
	}
}

const allTags = "repos/acme/gh-mate/git/matching-refs/tags/"

// hotfixEnv serves a start of hotfix/crash (PR #6) for a repository with the
// given .gh-mate and tags.
func hotfixEnv(t *testing.T, config, tagPath, tags string) *startEnv {
	e := newStartEnv(t)
	e.now = func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }
	e.pages[cfgDevelop] = "HTTP 404"
	if config != "" {
		e.pages[cfgDevelop] = base64File(config)
	}
	e.pages[cfgMain] = e.pages[cfgDevelop]
	e.pages[e.prList("hotfix/crash")] = "[]"
	e.pages[tagPath] = tags
	e.postPages[pullsPost] = prJSON(6, "hotfix/crash", "main")
	e.postPages["repos/acme/gh-mate/issues/6/labels"] = `[]`
	return e
}

func (e *startEnv) openHotfix(labels ...string) {
	var ls []string
	for _, l := range labels {
		ls = append(ls, fmt.Sprintf(`{"name":%q}`, l))
	}
	e.pages[e.prList("hotfix/crash")] = fmt.Sprintf(`[{"number":6,"state":"open","head":{"ref":"hotfix/crash"},"base":{"ref":"main"},"labels":[%s]}]`, strings.Join(ls, ","))
}

func TestStartHotfixCommitsTheSectionOfTheNextPatchAfterOpeningThePR(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	doc := gitIn(t, e.bare, "show", "hotfix/crash:CHANGELOG.md")
	if want := "# Changelog\n\n## 2.0.1 - 2026-12-06\n\n### Fixes\n- hotfix/crash (#6)"; doc != want {
		t.Errorf("CHANGELOG.md = %q", doc)
	}
	if e.commitsAhead(t, "hotfix/crash", "main") != "2" || gitIn(t, e.dir, "status", "--porcelain") != "" {
		t.Error("the start commit and the changelog commit, nothing left behind")
	}
	tip := gitIn(t, e.dir, "rev-parse", "HEAD")

	e.openHotfix("release-type/patch")
	gitIn(t, e.dir, "switch", "-q", "develop")
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "rev-parse", "HEAD"); got != tip {
		t.Error("running start again must not add another changelog commit")
	}
	if e.errOut.Len() != 0 && strings.Contains(e.errOut.String(), "note:") {
		t.Errorf("a plain rerun has nothing to warn about: %q", e.errOut)
	}
}

func TestStartHotfixDoesNotOpenAPRWithoutKnowingTheTags(t *testing.T) {
	e := hotfixEnv(t, "", allTags, "HTTP 500")
	before := gitIn(t, e.dir, "for-each-ref")
	if err := e.run(false, "", "start", "hotfix", "crash"); err == nil {
		t.Fatal("tags that cannot be read are an error")
	}
	if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
		t.Errorf("nothing may change: %v", e.posts)
	}
}

func TestStartHotfixWithoutATagSaysThereIsNoSection(t *testing.T) {
	e := hotfixEnv(t, "", allTags, "[]")
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	if e.commitsAhead(t, "hotfix/crash", "main") != "1" {
		t.Error("only the start commit")
	}
	if !strings.Contains(e.errOut.String(), "no tag yet") {
		t.Errorf("stderr = %q", e.errOut)
	}
}

func TestStartHotfixSaysWhenTheSectionOfTheVersionBelongsToSomethingElse(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	gitIn(t, e.dir, "switch", "-q", "main")
	if err := os.WriteFile(filepath.Join(e.dir, "CHANGELOG.md"), []byte("# Changelog\n\n## 2.0.1 - 2026-12-01\n\n### Fixes\n- hotfix/other (#61)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.dir, "add", "CHANGELOG.md")
	gitIn(t, e.dir, "commit", "-q", "-m", "untagged hotfix")
	gitIn(t, e.dir, "push", "-q", "origin", "main")
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.errOut.String(), "does not list #6") || e.commitsAhead(t, "hotfix/crash", "main") != "1" {
		t.Errorf("stderr = %q", e.errOut)
	}
}

func TestStartHotfixRerunFinishesAFailedChangelogCommit(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	hook := filepath.Join(e.dir, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n! git diff --cached --name-only | grep -q CHANGELOG.md\n"), 0o700); err != nil { // #nosec G306 -- test hook
		t.Fatal(err)
	}
	if err := e.run(false, "", "start", "hotfix", "crash"); err == nil || !strings.Contains(err.Error(), "#6") {
		t.Fatalf("err = %v", err)
	}
	if out := gitIn(t, e.dir, "status", "--porcelain"); out != "" {
		t.Fatalf("a failed commit must leave nothing behind: %q", out)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	e.openHotfix("release-type/patch")
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gitIn(t, e.bare, "show", "hotfix/crash:CHANGELOG.md"), "(#6)") {
		t.Error("the rerun must commit and push the changelog")
	}
}

func TestStartHotfixNeverWritesThroughASymlink(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.dir, "CHANGELOG.md")); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "start", "hotfix", "crash"); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "precious" {
		t.Errorf("the file behind the symlink was overwritten: %q", got)
	}
}

func TestStartHotfixOfAMonorepoLabelsTheServiceAndWritesItsSection(t *testing.T) {
	e := hotfixEnv(t, monorepoConfig, tagsBilling, tagRefs("billing/1.0.0", oldSHA))
	if err := e.run(false, "", "start", "hotfix", "Billing", "crash"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 2 || e.posts[1] != `repos/acme/gh-mate/issues/6/labels {"labels":["release-type/patch","service/billing"]}` {
		t.Errorf("posts = %v", e.posts)
	}
	if doc := gitIn(t, e.bare, "show", "hotfix/crash:CHANGELOG.md"); !strings.Contains(doc, "## billing 1.0.1 - 2026-12-06") {
		t.Errorf("CHANGELOG.md:\n%s", doc)
	}
}

// The branch does not carry the service, so a hotfix of another one with the
// same name would reuse this PR and give it two services.
func TestStartHotfixRefusesTheOpenPROfAnotherService(t *testing.T) {
	for _, args := range [][]string{{"start", "hotfix", "billing", "crash"}, {"start", "--dry-run", "hotfix", "billing", "crash"}} {
		e := hotfixEnv(t, monorepoConfig, tagsBilling, tagRefs("billing/1.0.0", oldSHA))
		e.openHotfix("release-type/patch", "service/mail")
		before := gitIn(t, e.dir, "for-each-ref")
		if err := e.run(false, "", args...); err == nil || !strings.Contains(err.Error(), "service/mail") {
			t.Errorf("%v: err = %v", args, err)
		}
		if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
			t.Errorf("%v: nothing may change: %v", args, e.posts)
		}
	}
}

func TestDryRunStartHotfixSaysTheLabelsAndTheSection(t *testing.T) {
	e := hotfixEnv(t, monorepoConfig, tagsBilling, tagRefs("billing/1.0.0", oldSHA))
	out, err := dryRun(t, e, "start", "hotfix", "billing", "crash")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "release-type/patch", "service/billing", "Would add billing 1.0.1 to CHANGELOG.md")

	e = hotfixEnv(t, "", allTags, "[]")
	if out, err = dryRun(t, e, "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "no tag yet")
}

// check and tag read the main branch: a hotfix started with other services
// would carry a label and a version they refuse.
func TestStartHotfixRefusesServicesThatDifferOnMain(t *testing.T) {
	e := hotfixEnv(t, "[services]\n    list = billing\n", allTags, "[]")
	e.pages[cfgMain] = "HTTP 404"
	before := gitIn(t, e.dir, "for-each-ref")
	err := e.run(false, "", "start", "hotfix", "crash")
	if err == nil || !strings.Contains(err.Error(), "same services on main and develop") {
		t.Errorf("err = %v", err)
	}
	if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref") != before {
		t.Errorf("nothing may change: %v", e.posts)
	}
}

// A service added on develop and not released yet must not block the hotfixes
// of the services main already lists: check and tag read the one that is there.
func TestStartHotfixOfAServiceBothBranchesListIgnoresAnotherThatDiffers(t *testing.T) {
	develop := monorepoConfig + "[service \"notify\"]\n    path = services/notify\n"
	develop = strings.Replace(develop, "list = billing mail", "list = billing mail notify", 1)
	e := hotfixEnv(t, develop, tagsBilling, tagRefs("billing/1.0.0", oldSHA))
	e.pages[cfgMain] = base64File(monorepoConfig)
	if err := e.run(false, "", "start", "hotfix", "billing", "crash"); err != nil {
		t.Fatalf("err = %v", err)
	}

	e = hotfixEnv(t, develop, tagsBilling, tagRefs("billing/1.0.0", oldSHA))
	e.pages[cfgMain] = base64File(monorepoConfig)
	err := e.run(false, "", "start", "hotfix", "notify", "crash")
	if err == nil || !strings.Contains(err.Error(), "notify") || !strings.Contains(err.Error(), "main") {
		t.Errorf("a service main does not list must still be refused: %v", err)
	}
	if len(e.posts) != 0 {
		t.Errorf("nothing may change: %v", e.posts)
	}
}

// One service on one branch and several on the other change the labels and the
// version a hotfix needs, so the lists must still match.
func TestStartHotfixRefusesOneServiceOnOneBranchAndSeveralOnTheOther(t *testing.T) {
	for name, mainConfig := range map[string]string{
		"one service on main": "[services]\n    list = billing\n",
		"no service on main":  "",
		"several, then one":   monorepoConfig,
	} {
		develop, main := monorepoConfig, mainConfig
		if name == "several, then one" {
			develop, main = "[services]\n    list = billing\n", monorepoConfig
		}
		e := hotfixEnv(t, develop, tagsBilling, tagRefs("billing/1.0.0", oldSHA))
		e.pages[cfgMain] = "HTTP 404"
		if main != "" {
			e.pages[cfgMain] = base64File(main)
		}
		args := []string{"start", "hotfix", "billing", "crash"}
		if name == "several, then one" {
			args = []string{"start", "hotfix", "crash"}
		}
		err := e.run(false, "", args...)
		if err == nil || !strings.Contains(err.Error(), "same services on main and develop") {
			t.Errorf("%s: err = %v", name, err)
		}
		if len(e.posts) != 0 {
			t.Errorf("%s: nothing may change: %v", name, e.posts)
		}
	}
}

// Refused before the branch is pushed or the PR opened, dry run included.
func TestStartHotfixWithAnUntrackedChangelogChangesNothing(t *testing.T) {
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
		if err := os.WriteFile(filepath.Join(e.dir, "CHANGELOG.md"), []byte("mine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := gitIn(t, e.dir, "for-each-ref", "refs/heads")
		err := e.run(false, "", append([]string{"start", "hotfix", "crash"}, extra...)...)
		if err == nil || !strings.Contains(err.Error(), "not tracked") {
			t.Errorf("%v: err = %v", extra, err)
		}
		if len(e.posts) != 0 || gitIn(t, e.dir, "for-each-ref", "refs/heads") != before {
			t.Errorf("%v: nothing may change: %v", extra, e.posts)
		}
	}
}

// The order of a service list means nothing.
func TestStartHotfixAcceptsTheSameServicesInAnotherOrder(t *testing.T) {
	e := hotfixEnv(t, "[services]\n    list = billing mail\n", "repos/acme/gh-mate/git/matching-refs/tags/mail/", "[]")
	e.pages[cfgMain] = base64File("[services]\n    list = Mail billing\n")
	if err := e.run(false, "", "start", "hotfix", "mail", "crash"); err != nil {
		t.Fatal(err)
	}
}

// Two hotfixes in flight write their section at the same place of CHANGELOG.md.
// When the other one lands first, update must not leave a conflict in a file the
// tool wrote itself: it takes the target's copy and writes this PR's section
// again, under the next version.
func TestUpdateOfAHotfixResolvesTheConflictOfItsOwnChangelogSection(t *testing.T) {
	for _, draft := range []bool{false, true} {
		e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
		if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
			t.Fatal(err)
		}
		e.openHotfix("release-type/patch")
		if draft {
			e.pages[e.prList("hotfix/crash")] = strings.Replace(e.pages[e.prList("hotfix/crash")], `"state":"open"`, `"state":"open","draft":true`, 1)
		}
		e.serverCommit(t, "main", "CHANGELOG.md", "# Changelog\n\n## 2.0.1 - 2026-12-06\n\n### Fixes\n- hotfix/other (#9)\n")
		e.pages[allTags] = tagRefs("2.0.0", oldSHA, "2.0.1", oldSHA)

		if err := e.run(false, "", "update"); err != nil {
			t.Fatalf("draft=%v: %v", draft, err)
		}
		doc := gitIn(t, e.bare, "show", "hotfix/crash:CHANGELOG.md")
		mine, other := strings.Index(doc, "## 2.0.2"), strings.Index(doc, "## 2.0.1")
		if mine < 0 || other < 0 || mine > other || strings.Contains(doc, "<<<<") || strings.Contains(doc, ">>>>") ||
			!strings.Contains(doc[mine:other], "(#6)") || !strings.Contains(doc[other:], "(#9)") || strings.Count(doc, "(#6)") != 1 {
			t.Errorf("draft=%v: CHANGELOG.md = %q", draft, doc)
		}
		if gitIn(t, e.bare, "merge-base", "--is-ancestor", "main", "hotfix/crash") != "" {
			t.Errorf("draft=%v: the branch must carry the target", draft)
		}
		if busy, _ := (gitops.Repo{Dir: e.dir}).InProgress(); busy != "" || gitIn(t, e.dir, "status", "--porcelain") != "" {
			t.Errorf("draft=%v: nothing may be left half done (%q)", draft, busy)
		}
	}
}

// Any other conflict is not the tool's to resolve: it stops as before, with the
// branch untouched.
func TestUpdateOfAHotfixStopsWhenMoreThanItsChangelogConflicts(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "app.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.dir, "add", "app.txt")
	gitIn(t, e.dir, "commit", "-q", "-m", "fix: my change")
	gitIn(t, e.dir, "push", "-q", "origin", "hotfix/crash")
	e.openHotfix("release-type/patch")
	e.serverCommit(t, "main", "app.txt", "theirs")
	e.serverCommit(t, "main", "CHANGELOG.md", "# Changelog\n\n## 2.0.1 - 2026-12-06\n\n### Fixes\n- hotfix/other (#9)\n")
	e.pages[allTags] = tagRefs("2.0.0", oldSHA, "2.0.1", oldSHA)
	before := e.originTip(t, "hotfix/crash")

	err := e.run(false, "", "update")
	if err == nil || !strings.Contains(err.Error(), "git merge --abort") {
		t.Fatalf("err = %v", err)
	}
	if e.originTip(t, "hotfix/crash") != before {
		t.Error("nothing is pushed on a conflict a person has to solve")
	}
	if busy, _ := (gitops.Repo{Dir: e.dir}).InProgress(); busy != "merge" {
		t.Errorf("the merge must be left in progress for the person to finish, got %q", busy)
	}
}

// Two releases of different services in flight write at the same place too.
func TestUpdateOfAReleaseResolvesTheConflictOfItsOwnChangelogSection(t *testing.T) {
	e, _ := releaseWithHistory(t)
	e.pages[cfgMain] = e.pages[cfgDevelop]
	if err := e.run(false, "", "start", "release", "billing", "minor"); err != nil {
		t.Fatal(err)
	}
	e.pages[e.prList("release/billing-1.1.0")] = "[" + openPR("release/billing-1.1.0", "main", e.originTip(t, "release/billing-1.1.0"), false, "release-type/minor") + "]"
	e.serverCommit(t, "main", "CHANGELOG.md", "# Changelog\n\n## mail 1.0.1 - 2026-12-06\n\n### Features\n- feature/other (#9)\n")
	e.noPRs = true                            // the commit of the other service's release and the merge commit that update makes
	e.knownToGitHub = func(sha string) bool { // GitHub only knows what was pushed
		return exec.Command("git", "-C", e.bare, "cat-file", "-e", sha+"^{commit}").Run() == nil
	}

	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	doc := gitIn(t, e.bare, "show", "release/billing-1.1.0:CHANGELOG.md")
	for _, want := range []string{"## billing 1.1.0 - 2026-12-06", "- feature/proj-31-login (#12)", "## mail 1.0.1 - 2026-12-06", "- feature/other (#9)"} {
		if !strings.Contains(doc, want) {
			t.Errorf("CHANGELOG.md lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "<<<<") || strings.Count(doc, "## billing 1.1.0") != 1 {
		t.Errorf("CHANGELOG.md = %q", doc)
	}
	if busy, _ := (gitops.Repo{Dir: e.dir}).InProgress(); busy != "" || gitIn(t, e.dir, "status", "--porcelain") != "" {
		t.Errorf("nothing may be left half done (%q)", busy)
	}
}

// With rerere on, git reuses a resolution it has recorded and leaves nothing
// "unmerged" on the second time the same conflict comes up: update must still
// recognise the changelog conflict and give the same result.
func TestUpdateOfAHotfixWorksWithGitRerereOn(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	e.openHotfix("release-type/patch")
	gitIn(t, e.dir, "config", "rerere.enabled", "true")
	gitIn(t, e.dir, "config", "rerere.autoupdate", "true")
	e.serverCommit(t, "main", "CHANGELOG.md", "# Changelog\n\n## 2.0.1 - 2026-12-06\n\n### Fixes\n- hotfix/other (#9)\n")
	e.pages[allTags] = tagRefs("2.0.0", oldSHA, "2.0.1", oldSHA)
	before := gitIn(t, e.dir, "rev-parse", "HEAD")

	for pass := 1; pass <= 2; pass++ {
		if err := e.run(false, "", "update"); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
		doc := gitIn(t, e.bare, "show", "hotfix/crash:CHANGELOG.md")
		if strings.Contains(doc, "<<<<") || !strings.Contains(doc, "## 2.0.2") || !strings.Contains(doc, "(#9)") || strings.Count(doc, "(#6)") != 1 {
			t.Fatalf("pass %d: CHANGELOG.md = %q", pass, doc)
		}
		if pass == 1 { // go back, as if the same conflict came up again
			gitIn(t, e.dir, "reset", "-q", "--hard", before)
			gitIn(t, e.dir, "push", "-q", "--force", "origin", "hotfix/crash")
		}
	}
}
