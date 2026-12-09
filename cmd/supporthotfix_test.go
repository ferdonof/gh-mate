package cmd

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	hotfixOnLine = "hotfix/fix-totals"
	cfgSupport   = "repos/acme/gh-mate/contents/.gh-mate?ref=support%2F1.2"
)

// lineEnv is a hotfix branch with an open PR into support/1.2, a line that
// carries a commit develop and main do not have, and develop ahead of the line.
func lineEnv(t *testing.T) (*startEnv, string) {
	t.Helper()
	e := newStartEnv(t)
	gitIn(t, e.dir, "push", "-q", "origin", "origin/main:refs/heads/support/1.2")
	e.serverCommit(t, "support/1.2", "line.txt", "on the line")
	gitIn(t, e.dir, "fetch", "-q", "origin")
	tip := e.workBranch(t, hotfixOnLine, "support/1.2")
	e.serverCommit(t, "support/1.2", "later.txt", "later on the line")
	e.pages[e.prList(hotfixOnLine)] = "[" + openPR(hotfixOnLine, "support/1.2", tip, true, "release-type/patch") + "]"
	e.pages[cfgSupport] = "HTTP 404"
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, approval(tip))
	e.require("support/1.2", "", "[]")
	e.pages[cfgDevelop] = "HTTP 404"
	e.pages[cfgMain] = "HTTP 404"
	e.patchPages = map[string]string{closePath: `{"state":"closed"}`}
	return e, tip
}

func TestUpdateABranchOfASupportLineTakesTheLineNotMain(t *testing.T) {
	e, _ := lineEnv(t)
	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	if got := subjects(t, e.bare, "refs/heads/"+hotfixOnLine); !strings.Contains(got, "theirs later.txt") || strings.Contains(got, "line.txt") == false {
		t.Errorf("history of the hotfix = %q: it must hold the commits of the line", got)
	}
	gitIn(t, e.bare, "merge-base", "--is-ancestor", e.originTip(t, "support/1.2"), e.originTip(t, hotfixOnLine))
}

func TestStatusDoesNotFlagAHotfixThatGoesIntoItsSupportLine(t *testing.T) {
	e, _ := lineEnv(t)
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if strings.Contains(out, "but a hotfix branch goes into") || !strings.Contains(out, "from support/1.2, into support/1.2") || !strings.Contains(out, "Commits: 1 ahead, 1 behind origin/support/1.2") {
		t.Errorf("status:\n%s", out)
	}
	// The same PR into main is still the expected one, and a PR into some other
	// branch is still flagged.
	key := e.prList(hotfixOnLine)
	e.pages[key] = strings.Replace(e.pages[key], `"base":{"ref":"support/1.2"`, `"base":{"ref":"develop"`, 1)
	e.out.Reset()
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), `PR #7 goes into "develop", but a hotfix branch goes into main`) || !strings.Contains(e.out.String(), "from main, into main") {
		t.Errorf("status:\n%s", e.out)
	}
}

func TestAbortAHotfixOfASupportLineReturnsToTheLine(t *testing.T) {
	e, _ := lineEnv(t)
	if err := e.run(true, "y\n", "abort", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "support/1.2" {
		t.Errorf("returned to %q, want support/1.2", got)
	}
	if e.remoteHas(t, hotfixOnLine) || strings.Contains(localBranches(t, e.dir), hotfixOnLine) {
		t.Error("the hotfix is gone on both sides")
	}
}

func TestACheckOfAHotfixIntoItsSupportLineOnlyAsksForWhatAHotfixAsks(t *testing.T) {
	e, _ := lineEnv(t)
	if err := os.WriteFile(filepath.Join(e.dir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.run(false, "", "check"); err != nil {
		t.Fatalf("a hotfix with its patch label into support/1.2 is valid: %v\n%s", err, e.out)
	}
}

const (
	cfgSupportAfterMerge = cfgSupport
	tagsAll              = "repos/acme/gh-mate/git/matching-refs/tags/"
)

// mergedOnLine is a hotfix merged into support/1.2, with tags of three lines.
func mergedOnLine(t *testing.T) *startEnv {
	t.Helper()
	e := newStartEnv(t)
	e.pages[prPath] = strings.Replace(mergedPR("hotfix/fix-totals", "release-type/patch"), `"base":{"ref":"main"}`, `"base":{"ref":"support/1.2"}`, 1)
	e.pages[cfgSupportAfterMerge] = "HTTP 404"
	e.pages[tagsAll] = tagRefs("1.2.0", oldSHA, "1.2.3", oldSHA, "1.3.0", oldSHA, "2.0.1", oldSHA)
	e.pages["repos/acme/gh-mate/releases/tags/1.2.4"] = "HTTP 404"
	e.pages[changelogAt(mergeSHA)] = "HTTP 404"
	e.postPages[refsPost], e.postPages[releasesPost] = `{}`, `{"id":1}`
	return e
}

func TestTagOfAHotfixOnASupportLineTagsTheNextPatchOfTheLineAndOpensNoSyncPR(t *testing.T) {
	e := mergedOnLine(t)
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 2 || e.posts[0] != refsPost+` {"ref":"refs/tags/1.2.4","sha":"`+mergeSHA+`"}` || !strings.HasPrefix(e.posts[1], releasesPost+" ") {
		t.Fatalf("a tag and a release, and no PR: %v", e.posts)
	}
	out := e.out.String()
	if strings.Contains(out, "Sync PR") || !strings.Contains(out, "support/1.2") || !strings.Contains(out, "develop and main") || !strings.Contains(out, "yourself") {
		t.Errorf("it says the fix must be taken to develop and main by the user:\n%s", out)
	}
}

func TestTagOfAHotfixOnASupportLineAgainCreatesNothing(t *testing.T) {
	e := mergedOnLine(t)
	e.pages[tagsAll] = tagRefs("1.2.3", oldSHA, "1.2.4", mergeSHA)
	e.pages["repos/acme/gh-mate/releases/tags/1.2.4"] = `{"id":1}`
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 0 || !strings.Contains(e.out.String(), "already exists") {
		t.Errorf("posts = %v\n%s", e.posts, e.out)
	}
}

func TestTagDryRunOnASupportLineSaysItOpensNoSyncPR(t *testing.T) {
	e := mergedOnLine(t)
	if err := e.run(false, "", "tag", "--pr", "7", "--dry-run", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	pending, _ := doc["pending"].([]any)
	if len(e.posts) != 0 || doc["tag"] != "1.2.4" || doc["sync_pr"] != nil || doc["sync_by_hand"] != true || len(pending) != 2 {
		t.Errorf("posts = %v doc = %v", e.posts, doc)
	}
	e = mergedOnLine(t)
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err != nil {
		t.Fatal(err)
	}
	if doc = finishDoc(t, e); doc["sync_pr"] != nil || doc["sync_by_hand"] != true || doc["tag_created"] != true {
		t.Errorf("doc = %v", doc)
	}
}

func TestTagIntoMainStillOpensItsSyncPR(t *testing.T) {
	e := tagEnv(t, "hotfix/fix-totals", "release-type/patch")
	e.pages[tagsBilling] = tagRefs("billing/1.5.0", oldSHA)
	e.pages["repos/acme/gh-mate/releases/tags/billing/1.5.1"] = "HTTP 404"
	e.pages["repos/acme/gh-mate/git/ref/heads/automated/sync-billing-1.5.1"] = "HTTP 404"
	q := url.Values{"head": {"acme:automated/sync-billing-1.5.1"}, "state": {"all"}, "per_page": {"100"}}
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = "[]"
	q.Set("state", "open")
	e.pages["repos/acme/gh-mate/pulls?"+q.Encode()] = "[]"
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err != nil {
		t.Fatal(err)
	}
	if doc := finishDoc(t, e); doc["sync_pr"] == nil || doc["sync_by_hand"] != false {
		t.Errorf("doc = %v", doc)
	}
}

func TestFinishAHotfixOnASupportLineLandsOnTheLineTagsItAndOpensNoSyncPR(t *testing.T) {
	e, tip := lineEnv(t)
	e.pages[prPath] = openPR(hotfixOnLine, "support/1.2", tip, false, "release-type/patch")
	e.pages[tagsAll] = tagRefs("1.2.0", oldSHA, "1.2.3", oldSHA, "1.3.0", oldSHA, "2.0.1", oldSHA)
	e.putPages = map[string]string{mergePath: ""}
	e.postPages[refsPost], e.postPages[releasesPost] = `{}`, `{"id":1}`
	e.onPut = func(string) {
		sha := e.serverMerge(t, hotfixOnLine, "support/1.2", "squash")
		e.pages[prPath] = strings.Replace(strings.Replace(mergedPR(hotfixOnLine, "release-type/patch"), mergeSHA, sha, 1), `"base":{"ref":"main"}`, `"base":{"ref":"support/1.2"}`, 1)
		e.pages[changelogAt(sha)] = "HTTP 404"
		e.pages["repos/acme/gh-mate/releases/tags/1.2.4"] = "HTTP 404"
	}
	if err := e.run(false, "", "finish", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "support/1.2" {
		t.Errorf("a hotfix of a line lands on the line, not on develop: %q", got)
	}
	if len(e.posts) != 2 || !strings.Contains(e.posts[0], `"refs/tags/1.2.4"`) || strings.Contains(strings.Join(e.posts, " "), "pulls") {
		t.Errorf("a tag and a release, no PR: %v", e.posts)
	}
	if out := e.out.String(); strings.Contains(out, "Sync PR") || !strings.Contains(out, "develop and main yourself") {
		t.Errorf("out:\n%s", out)
	}
}
