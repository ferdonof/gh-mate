package cmd

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

const (
	mergeSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	oldSHA   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func mergedPR(head string, labels ...string) string {
	var ls []string
	for _, l := range labels {
		ls = append(ls, fmt.Sprintf(`{"name":%q}`, l))
	}
	return fmt.Sprintf(`{"number":7,"state":"closed","merged":true,"merged_at":"2026-12-06T10:00:00Z","merge_commit_sha":%q,"head":{"ref":%q},"base":{"ref":"main"},"labels":[%s]}`,
		mergeSHA, head, strings.Join(ls, ","))
}

func tagRefs(pairs ...string) string {
	var items []string
	for i := 0; i < len(pairs); i += 2 {
		items = append(items, fmt.Sprintf(`{"ref":"refs/tags/%s","object":{"sha":%q,"type":"commit"}}`, pairs[i], pairs[i+1]))
	}
	return "[" + strings.Join(items, ",") + "]"
}

const (
	tagsBilling  = "repos/acme/gh-mate/git/matching-refs/tags/billing/"
	refsPost     = "repos/acme/gh-mate/git/refs"
	releasesPost = "repos/acme/gh-mate/releases"
	pullsPost    = "repos/acme/gh-mate/pulls"
)

// tagEnv serves a merged release PR for a repo whose .gh-mate lists billing.
func tagEnv(t *testing.T, head string, labels ...string) *startEnv {
	e := newStartEnv(t)
	e.pages[prPath] = mergedPR(head, labels...)
	e.pages[cfgMain] = base64File("[services]\n    list = billing\n")
	e.postPages[refsPost] = `{}`
	e.postPages[releasesPost] = `{"id":1}`
	e.postPages[pullsPost] = prJSON(12, "automated/sync-billing-1.5.0", "develop")
	e.pages[changelogAt(mergeSHA)] = "HTTP 404"
	return e
}

func changelogAt(ref string) string { return "repos/acme/gh-mate/contents/CHANGELOG.md?ref=" + ref }

func (e *startEnv) serveTagSteps(releaseExists, branchExists bool, syncPRs string) {
	rel := "repos/acme/gh-mate/releases/tags/billing/1.5.0"
	br := "repos/acme/gh-mate/git/ref/heads/automated/sync-billing-1.5.0"
	e.pages[rel], e.pages[br] = "HTTP 404", "HTTP 404"
	if releaseExists {
		e.pages[rel] = `{"id":1}`
	}
	if branchExists {
		e.pages[br] = `{}`
	}
	q := url.Values{"head": {"acme:automated/sync-billing-1.5.0"}, "state": {"open"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = syncPRs
	q.Set("state", "all")
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = syncPRs
}

func TestTagCreatesTheTagTheReleaseAndTheSyncPR(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 4 {
		t.Fatalf("posts = %v", e.posts)
	}
	if e.posts[0] != refsPost+` {"ref":"refs/tags/billing/1.5.0","sha":"`+mergeSHA+`"}` {
		t.Errorf("the tag goes on the merge commit: %s", e.posts[0])
	}
	if !strings.HasPrefix(e.posts[1], releasesPost+" ") || !strings.Contains(e.posts[1], `"tag_name":"billing/1.5.0"`) {
		t.Errorf("release: %s", e.posts[1])
	}
	if strings.Contains(e.posts[1], "make_latest") {
		t.Errorf("a release of the main branch leaves the latest one to GitHub: %s", e.posts[1])
	}
	if e.posts[2] != refsPost+` {"ref":"refs/heads/automated/sync-billing-1.5.0","sha":"`+mergeSHA+`"}` {
		t.Errorf("sync branch: %s", e.posts[2])
	}
	if !strings.Contains(e.posts[3], `"base":"develop"`) || !strings.Contains(e.posts[3], `"head":"automated/sync-billing-1.5.0"`) || !strings.Contains(e.posts[3], `"draft":false`) {
		t.Errorf("sync PR: %s", e.posts[3])
	}
	if out := e.out.String(); !strings.Contains(out, "billing/1.5.0") || !strings.Contains(out, "pull/12") {
		t.Errorf("output = %q", out)
	}
}

func TestTagTwiceCreatesNothingTheSecondTime(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.serveTagSteps(true, true, "["+prJSON(12, "automated/sync-billing-1.5.0", "develop")+"]")
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 0 {
		t.Errorf("a rerun must not write anything: %v", e.posts)
	}
}

// mergedSync serves a sync PR already merged into base, with head as its tip.
func (e *startEnv) mergedSync(base, head string) {
	q := url.Values{"head": {"acme:automated/sync-billing-1.5.0"}, "state": {"all"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = fmt.Sprintf(`[{"number":12,"state":"closed","merged_at":"2026-12-06T10:00:00Z","html_url":"https://github.com/acme/gh-mate/pull/12","head":{"ref":"automated/sync-billing-1.5.0","sha":%q},"base":{"ref":%q}}]`, head, base)
}

// A merged sync PR leaves no open one behind, and GitHub deletes its branch.
// Opening another would be refused, as there is nothing left to bring. Its tip
// is the release commit, or a later one where conflicts were solved.
func TestTagDoesNotRepeatASyncPRThatWasMerged(t *testing.T) {
	for name, tc := range map[string]struct{ head, compare string }{
		"the release commit": {head: mergeSHA},
		"conflicts solved":   {head: oldSHA, compare: `{"status":"ahead"}`},
	} {
		t.Run(name, func(t *testing.T) {
			e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
			e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
			e.serveTagSteps(true, false, "[]")
			e.mergedSync("develop", tc.head)
			e.pages["repos/acme/gh-mate/compare/"+mergeSHA+"..."+oldSHA+"?per_page=1"] = tc.compare
			if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
				t.Fatal(err)
			}
			if len(e.posts) != 0 {
				t.Errorf("nothing is left to create: %v", e.posts)
			}
			if out := e.out.String(); !strings.Contains(out, "Sync PR #12 (main -> develop) is already merged") {
				t.Errorf("output = %q", out)
			}
		})
	}
}

// A merged PR with the same branch name did not bring this release if it went
// elsewhere, or if it is from an earlier release of the same version.
func TestTagOpensTheSyncPRWhenTheMergedOneDidNotBringTheRelease(t *testing.T) {
	for name, tc := range map[string]struct{ base, compare string }{
		"another target": {base: "main"},
		"redone version": {base: "develop", compare: `{"status":"diverged"}`},
		"older tip":      {base: "develop", compare: `{"status":"behind"}`},
	} {
		t.Run(name, func(t *testing.T) {
			e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
			e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
			e.serveTagSteps(true, false, "[]")
			e.mergedSync(tc.base, oldSHA)
			e.pages["repos/acme/gh-mate/compare/"+mergeSHA+"..."+oldSHA+"?per_page=1"] = tc.compare
			if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
				t.Fatal(err)
			}
			if len(e.posts) != 2 || !strings.HasPrefix(e.posts[1], pullsPost+" ") {
				t.Errorf("posts = %v", e.posts)
			}
		})
	}
}

func TestTagCreatesNoSyncPRWhenItCannotTellWhatTheMergedOneBrought(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.serveTagSteps(true, false, "[]")
	e.mergedSync("develop", oldSHA)
	e.pages["repos/acme/gh-mate/compare/"+mergeSHA+"..."+oldSHA+"?per_page=1"] = "HTTP 500"
	if err := e.run(false, "", "tag", "--pr", "7"); err == nil {
		t.Error("expected an error")
	}
	if len(e.posts) != 0 {
		t.Errorf("posts = %v", e.posts)
	}
}

// One closed without merging left develop without the release: it is opened again.
func TestTagReopensASyncPRThatWasClosedUnmerged(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.serveTagSteps(true, true, "[]")
	q := url.Values{"head": {"acme:automated/sync-billing-1.5.0"}, "state": {"all"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = `[{"number":11,"state":"closed","head":{"ref":"automated/sync-billing-1.5.0"},"base":{"ref":"develop"}}]`
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 1 || !strings.HasPrefix(e.posts[0], pullsPost+" ") {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestTagResumesAfterAFailureInTheMiddle(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	e.postPages[releasesPost] = "HTTP 500"
	err := e.run(false, "", "tag", "--pr", "7")
	if err == nil || !strings.Contains(err.Error(), "run gh mate tag again") {
		t.Fatalf("err = %v", err)
	}
	if len(e.posts) != 2 { // the tag was created, the release failed, nothing after
		t.Errorf("posts = %v", e.posts)
	}
	// The tag now exists on the merge commit: the rerun only does the rest.
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.postPages[releasesPost] = `{"id":1}`
	e.posts = nil
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	for _, p := range e.posts {
		if strings.Contains(p, "refs/tags/") {
			t.Errorf("the tag must not be created twice: %v", e.posts)
		}
	}
	if len(e.posts) != 3 {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestTagStopsOnAStaleVersionWithoutWritingAnything(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.5.0", oldSHA)
	if err := e.run(false, "", "tag", "--pr", "7"); err == nil || !strings.Contains(err.Error(), "another commit") {
		t.Errorf("err = %v", err)
	}
	e.pages[tagsBilling] = tagRefs("billing/1.6.0", oldSHA)
	if err := e.run(false, "", "tag", "--pr", "7"); err == nil || !strings.Contains(err.Error(), "stale-version") {
		t.Errorf("err = %v", err)
	}
	if len(e.posts) != 0 {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestTagRefusesAPRThatIsNotMerged(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[prPath] = `{"number":7,"state":"open","merged":false,"head":{"ref":"release/billing-1.5.0"},"base":{"ref":"main"},"labels":[]}`
	if err := e.run(false, "", "tag", "--pr", "7"); err == nil || !strings.Contains(err.Error(), "not merged") {
		t.Errorf("err = %v", err)
	}
	if len(e.posts) != 0 {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestTagFindsTheMergedPROfTheCurrentBranch(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.checkoutNew(t, "release/billing-1.5.0")
	q := url.Values{"head": {"acme:release/billing-1.5.0"}, "state": {"all"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = "[" + mergedPR("release/billing-1.5.0", "release-type/minor") + "]"
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	if err := e.run(false, "", "tag"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 4 {
		t.Errorf("posts = %v", e.posts)
	}
}

func (e *startEnv) checkoutNew(t *testing.T, branch string) {
	t.Helper()
	gitIn(t, e.dir, "switch", "-q", "-c", branch)
}

func TestTagHotfix(t *testing.T) {
	e := newStartEnv(t)
	e.pages[prPath] = mergedPR("hotfix/ops-9-crash", "release-type/patch")
	e.pages[cfgMain] = base64File("[services]\n    list = billing\n")
	e.pages[tagsBilling] = tagRefs("billing/1.5.0", oldSHA)
	e.pages["repos/acme/gh-mate/releases/tags/billing/1.5.1"] = "HTTP 404"
	e.pages["repos/acme/gh-mate/git/ref/heads/automated/sync-billing-1.5.1"] = "HTTP 404"
	q := url.Values{"head": {"acme:automated/sync-billing-1.5.1"}, "state": {"all"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = "[]"
	q.Set("state", "open")
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = "[]"
	e.postPages[refsPost], e.postPages[releasesPost] = `{}`, `{"id":1}`
	e.pages[changelogAt(mergeSHA)] = "HTTP 404"
	e.postPages[pullsPost] = prJSON(13, "automated/sync-billing-1.5.1", "develop")
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.posts[0], `"refs/tags/billing/1.5.1"`) {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestTagRefusesToRunUnregistered(t *testing.T) {
	e := newStartEnv(t)
	gitIn(t, e.dir, "config", "--local", "--unset-all", "gh-mate.login")
	if err := e.run(false, "", "tag", "--pr", "7"); err == nil || !strings.Contains(err.Error(), "gh mate init") {
		t.Errorf("err = %v", err)
	}
}

func TestTagWithoutAMergedPRExplainsWhatToDo(t *testing.T) {
	e := newStartEnv(t)
	q := url.Values{"head": {"acme:develop"}, "state": {"all"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = "[]"
	err := e.run(false, "", "tag")
	if err == nil || strings.Contains(err.Error(), "open pull request") || !strings.Contains(err.Error(), "--pr") {
		t.Errorf("err = %v", err)
	}
}

func TestTagUsesTheChangelogSectionAsTheReleaseNotes(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	e.pages[changelogAt(mergeSHA)] = base64File("# Changelog\n\n## billing 1.5.0 - 2026-12-06\n\n### Features\n- PROJ-31: login (#12)\n\n## billing 1.4.0 - 2026-11-01\n\n- old (#1)\n")
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	notes := e.posts[1]
	if !strings.Contains(notes, "PROJ-31: login (#12)") || strings.Contains(notes, "old (#1)") {
		t.Errorf("the notes are the section of this version only: %s", notes)
	}
	if e.errOut.String() != "gh mate: github.com · acme/gh-mate · as alice\n" {
		t.Errorf("no warning expected: %q", e.errOut)
	}
}

func TestTagWarnsWhenThereIsNoChangelogSection(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.posts[1], `"body":"Release billing/1.5.0"`) || !strings.Contains(e.errOut.String(), "CHANGELOG") {
		t.Errorf("fallback notes and a warning expected: %s / %q", e.posts[1], e.errOut)
	}
}

func TestTagFailsClosedWhenTheChangelogCannotBeRead(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	e.pages[changelogAt(mergeSHA)] = "HTTP 500"
	err := e.run(false, "", "tag", "--pr", "7")
	if err == nil || !strings.Contains(err.Error(), "run gh mate tag again") {
		t.Errorf("err = %v", err)
	}
	for _, p := range e.posts {
		if strings.HasPrefix(p, releasesPost+" ") {
			t.Errorf("a release with guessed notes must not be published: %v", e.posts)
		}
	}
}

func TestTagDryRunSaysEachStepAndWritesNothing(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	if err := e.run(false, "", "tag", "--pr", "7", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 0 {
		t.Fatalf("a dry run writes nothing: %v", e.posts)
	}
	out := e.out.String()
	for _, w := range []string{"Would create the tag billing/1.5.0 on " + mergeSHA[:12], "Would publish the GitHub Release billing/1.5.0", "Would open the sync PR", dryRunDone} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func TestTagDryRunOfAFinishedReleaseSaysThereIsNothingToDo(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.serveTagSteps(true, true, "["+prJSON(12, "automated/sync-billing-1.5.0", "develop")+"]")
	if err := e.run(false, "", "tag", "--pr", "7", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if out := e.out.String(); strings.Contains(out, "Would") || !strings.Contains(out, "already") || len(e.posts) != 0 {
		t.Errorf("output = %q posts=%v", out, e.posts)
	}
}
