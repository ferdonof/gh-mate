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
