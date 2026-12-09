package cmd

import (
	"fmt"
	"strings"
	"testing"
)

// supportTags publishes lightweight and annotated tags on the commit that is
// there now, and serves them to the API the way GitHub lists them. It returns
// the commit.
func supportTags(t *testing.T, e *startEnv, names ...string) string {
	t.Helper()
	sha := gitIn(t, e.dir, "rev-parse", "HEAD")
	var refs []string
	for i, name := range names {
		if i%2 == 0 {
			gitIn(t, e.dir, "tag", name, sha)
		} else { // an annotated tag points to a tag object, not to the commit
			gitIn(t, e.dir, "tag", "-a", "-m", "release", name, sha)
		}
		gitIn(t, e.dir, "push", "-q", "origin", name)
		gitIn(t, e.dir, "tag", "-d", name)
		refs = append(refs, fmt.Sprintf(`{"ref":"refs/tags/%s","object":{"sha":%q,"type":"commit"}}`, name, sha))
	}
	// The API lists by prefix: the whole repository, and each service's own.
	for _, prefix := range append([]string{""}, servicePrefixes(names)...) {
		var some []string
		for i, name := range names {
			if strings.HasPrefix(name, prefix) {
				some = append(some, refs[i])
			}
		}
		e.pages["repos/acme/gh-mate/git/matching-refs/tags/"+prefix] = "[" + strings.Join(some, ",") + "]"
	}
	return sha
}

func TestStartSupportPublishesTheLatestTagOfTheLineAndTouchesNothingElse(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	sha := supportTags(t, e, "1.1.0", "1.2.0", "1.2.3", "1.3.0")
	before := gitIn(t, e.dir, "branch", "--show-current")
	if err := e.run(false, "", "start", "support", "1.2"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.bare, "rev-parse", "refs/heads/support/1.2"); got != sha {
		t.Errorf("origin's support/1.2 = %s, want the commit of 1.2.3 (%s)", got, sha)
	}
	if gitIn(t, e.dir, "branch", "--show-current") != before || strings.Contains(localBranches(t, e.dir), "support") || gitIn(t, e.dir, "status", "--porcelain") != "" {
		t.Error("the clone must not be touched: no switch and no local branch")
	}
	if len(e.posts) != 0 {
		t.Errorf("a support branch has no PR and no label: %v", e.posts)
	}
	out := e.out.String()
	if !strings.Contains(out, "support/1.2") || !strings.Contains(out, "1.2.3") || !strings.Contains(out, "gh mate start hotfix --on support/1.2") {
		t.Errorf("it says where it came from and how to fix on it: %q", out)
	}
}

func TestStartSupportOfAServiceUsesItsOwnTags(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = base64File("[services]\n    list = billing mail\n")
	sha := supportTags(t, e, "billing/1.2.0", "billing/1.2.7", "mail/1.2.9")
	if err := e.run(false, "", "start", "support", "billing", "1.2"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, e.bare, "rev-parse", "refs/heads/support/billing-1.2"); got != sha {
		t.Errorf("got %s", got)
	}
	if err := e.run(false, "", "start", "support", "1.2"); err == nil || !strings.Contains(err.Error(), "service") {
		t.Errorf("a monorepo names the service: %v", err)
	}
}

func TestStartSupportAgainChangesNothingAndSaysItExists(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	supportTags(t, e, "1.2.0")
	if err := e.run(false, "", "start", "support", "1.2"); err != nil {
		t.Fatal(err)
	}
	// A hotfix landed on it since: the branch is ahead of the tag, which is fine.
	gitIn(t, e.dir, "switch", "-q", "-c", "work", "origin/support/1.2")
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "fix: on the line")
	gitIn(t, e.dir, "push", "-q", "origin", "work:support/1.2")
	tip := gitIn(t, e.bare, "rev-parse", "refs/heads/support/1.2")
	e.out.Reset()
	if err := e.run(false, "", "start", "support", "1.2"); err != nil {
		t.Fatal(err)
	}
	if gitIn(t, e.bare, "rev-parse", "refs/heads/support/1.2") != tip || !strings.Contains(e.out.String(), "already") {
		t.Errorf("an existing line is kept: %q", e.out)
	}
}

func TestStartSupportRefusesABranchThatDoesNotHoldTheTag(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	supportTags(t, e, "1.2.0")
	gitIn(t, e.dir, "switch", "-q", "--orphan", "other")
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "unrelated")
	gitIn(t, e.dir, "push", "-q", "origin", "other:support/1.2")
	before := gitIn(t, e.bare, "rev-parse", "refs/heads/support/1.2")
	err := e.run(false, "", "start", "support", "1.2")
	if err == nil || !strings.Contains(err.Error(), "does not contain") || gitIn(t, e.bare, "rev-parse", "refs/heads/support/1.2") != before {
		t.Errorf("err = %v", err)
	}
}

func TestStartSupportStopsBeforeChangingAnythingOnBadInput(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"support", "4.0"}, "no tag"},
		{[]string{"support", "1.x"}, "MAJOR.MINOR"},
		{[]string{"support", "1.2", "--title", "A title"}, "--title"},
		{[]string{"support", "1.2", "--branch-only"}, "no PR"},
	} {
		e := newStartEnv(t)
		e.pages[cfgDevelop] = "HTTP 404"
		supportTags(t, e, "1.2.0")
		err := e.run(false, "", append([]string{"start"}, c.args...)...)
		if err == nil || !strings.Contains(err.Error(), c.want) || e.remoteHas(t, "support/1.2") || e.remoteHas(t, "support/4.0") {
			t.Errorf("%v: err = %v", c.args, err)
		}
	}
}

func TestStartSupportDryRunSaysWhatItWouldDoAndPublishesNothing(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	sha := supportTags(t, e, "1.2.0")
	if err := e.run(false, "", "start", "support", "1.2", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if e.remoteHas(t, "support/1.2") || !strings.Contains(out, "Would create the branch support/1.2") || !strings.Contains(out, "1.2.0") || !strings.Contains(out, sha[:12]) || !strings.Contains(out, dryRunDone) {
		t.Errorf("out = %q", out)
	}
}

func TestStartSupportJSONSaysTheBranchAndTheTagItCameFrom(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	supportTags(t, e, "1.2.0", "1.2.3")
	if err := e.run(false, "", "start", "support", "1.2", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["kind"] != "support" || doc["branch"] != "support/1.2" || doc["previous_tag"] != "1.2.3" || doc["resumed"] != false ||
		doc["pull_request"] != nil || doc["version"] != nil || doc["dry_run"] != false {
		t.Errorf("doc = %v", doc)
	}
	e.out.Reset()
	if err := e.run(false, "", "start", "support", "1.2", "--json"); err != nil {
		t.Fatal(err)
	}
	if doc = finishDoc(t, e); doc["resumed"] != true {
		t.Errorf("the second time it already existed: %v", doc)
	}
	e.out.Reset()
	if err := e.run(false, "", "start", "support", "1.2", "--json", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if doc = finishDoc(t, e); doc["dry_run"] != true || doc["resumed"] != true {
		t.Errorf("a dry run of an existing line says it exists: %v", doc)
	}
}

func servicePrefixes(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if i := strings.LastIndex(n, "/"); i >= 0 && !seen[n[:i+1]] {
			seen[n[:i+1]] = true
			out = append(out, n[:i+1])
		}
	}
	return out
}

// onSupport publishes support/1.2 from the tags 1.2.0 and 1.2.3 and serves what a
// hotfix started on it reads.
func onSupport(t *testing.T) *startEnv {
	t.Helper()
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	supportTags(t, e, "1.2.0", "1.2.3", "1.3.0", "2.0.1")
	if err := e.run(false, "", "start", "support", "1.2"); err != nil {
		t.Fatal(err)
	}
	e.out.Reset()
	e.pages[cfgMain] = "HTTP 404"
	e.pages[e.prList("hotfix/fix-totals")] = "[]"
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(6, "hotfix/fix-totals", "support/1.2")
	e.postPages["repos/acme/gh-mate/issues/6/labels"] = `[]`
	return e
}

func TestStartHotfixOnASupportLineIsCutFromItAndItsPRGoesThere(t *testing.T) {
	e := onSupport(t)
	if err := e.run(false, "", "start", "hotfix", "--on", "support/1.2", "fix", "totals"); err != nil {
		t.Fatal(err)
	}
	if e.commitsAhead(t, "hotfix/fix-totals", "support/1.2") == "0" {
		t.Error("the hotfix is cut from the support branch")
	}
	if len(e.posts) < 2 || !strings.Contains(e.posts[0], `"base":"support/1.2"`) || !strings.Contains(e.posts[0], `"head":"hotfix/fix-totals"`) ||
		!strings.Contains(e.posts[len(e.posts)-1], `"release-type/patch"`) {
		t.Errorf("posts = %v", e.posts)
	}
	if got := gitIn(t, e.dir, "branch", "--show-current"); got != "hotfix/fix-totals" {
		t.Errorf("on %q", got)
	}
}

func TestStartHotfixOnASupportLineTakesItsVersionFromThatLineOnly(t *testing.T) {
	e := onSupport(t)
	if err := e.run(false, "", "start", "hotfix", "--on", "support/1.2", "fix", "totals", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["version"] != "1.2.4" || doc["previous_tag"] != "1.2.3" || doc["target"] != "support/1.2" || doc["base"] != "support/1.2" {
		t.Errorf("1.3.0 and 2.0.1 are other lines: %v", doc)
	}
}

func TestStartHotfixOnALineThatDoesNotExistSaysHowToCreateItAndChangesNothing(t *testing.T) {
	e := onSupport(t)
	err := e.run(false, "", "start", "hotfix", "--on", "support/1.3", "fix", "totals")
	if err == nil || !strings.Contains(err.Error(), "gh mate start support 1.3") || e.remoteHas(t, "hotfix/fix-totals") || len(e.posts) != 0 {
		t.Errorf("err = %v posts = %v", err, e.posts)
	}
	if err := e.run(false, "", "start", "feature", "--on", "support/1.2", "login"); err == nil || !strings.Contains(err.Error(), "--on") {
		t.Errorf("--on is for hotfixes: %v", err)
	}
}
