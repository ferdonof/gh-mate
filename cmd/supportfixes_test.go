package cmd

import (
	"strings"
	"testing"
)

func TestStatusOfABranchWithoutTargetClaimsNoPosition(t *testing.T) {
	for _, branch := range []string{"develop", "support/1.2"} {
		e := newStartEnv(t)
		if branch != "develop" {
			gitIn(t, e.dir, "switch", "-q", "-c", branch)
		}
		e.pages[e.prList(branch)] = "[]"
		e.pages[e.allPRs(branch)] = "[]"
		if err := e.run(false, "", "status"); err != nil {
			t.Fatal(err)
		}
		out, errOut := e.out.String(), e.errOut.String()
		if !strings.Contains(out, "Branch "+branch) || !strings.Contains(out, "a shared branch") || strings.Contains(out, "into ") && strings.Contains(out, "from ") || strings.Contains(errOut, "note:") {
			t.Errorf("%s: out = %q, stderr = %q", branch, out, errOut)
		}
		e.out.Reset()
		if err := e.run(false, "", "status", "--json"); err != nil {
			t.Fatal(err)
		}
		doc := finishDoc(t, e)
		if doc["position"] != nil {
			t.Errorf("%s: there is no position to claim: %v", branch, doc["position"])
		}
		if got := doc["branch"].(map[string]any); got["target"] != nil || got["base"] != nil {
			t.Errorf("%s: an unknown base or target is null: %v", branch, got)
		}
	}
}

func TestStartSupportWarnsAboutTheCICheckTheLineCarries(t *testing.T) {
	const withCheck = "jobs:\n  check:\n    steps:\n      - uses: ferdonof/gh-mate@0123456789abcdef0123456789abcdef01234567\n"
	for _, c := range []struct {
		workflow string
		warns    bool
	}{{base64File(withCheck), true}, {base64File("jobs: {}\n"), false}, {"HTTP 404", false}} {
		e := newStartEnv(t)
		e.pages[cfgDevelop] = "HTTP 404"
		e.pages["repos/acme/gh-mate/contents/.github/workflows/gitflow.yml?ref=support%2F1.2"] = c.workflow
		supportTags(t, e, "1.2.0")
		if err := e.run(false, "", "start", "support", "1.2", "--json"); err != nil {
			t.Fatal(err)
		}
		warnings := ""
		for _, w := range finishDoc(t, e)["warnings"].([]any) {
			warnings += w.(string)
		}
		if got := strings.Contains(warnings, "v0.12.0") && strings.Contains(warnings, "first hotfix"); got != c.warns {
			t.Errorf("workflow %q: warnings = %q", c.workflow, warnings)
		}
	}
}

func TestTagOfASupportLineNeverMovesTheLatestRelease(t *testing.T) {
	e := mergedOnLine(t)
	if err := e.run(false, "", "tag", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	if len(e.posts) != 2 || !strings.Contains(e.posts[1], `"make_latest":"false"`) {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestUpdateOfASupportHotfixKeepsTheVersionOfItsLine(t *testing.T) {
	e := onSupport(t)
	if err := e.run(false, "", "start", "hotfix", "--on", "support/1.2", "fix", "totals"); err != nil {
		t.Fatal(err)
	}
	tip := gitIn(t, e.dir, "rev-parse", "HEAD")
	e.pages[e.prList("hotfix/fix-totals")] = "[" + openPR("hotfix/fix-totals", "support/1.2", tip, true, "release-type/patch") + "]"
	e.pages[cfgSupport] = "HTTP 404"
	e.serverCommit(t, "support/1.2", "CHANGELOG.md", "# Changelog\n\n## 1.2.4 - 2026-12-06\n\n### Fixes\n- hotfix/other (#9)\n")
	// 2.0.1 is the latest tag of the repository, and of another line.
	e.pages[tagsAll] = tagRefs("1.2.3", oldSHA, "1.2.4", oldSHA, "1.3.0", oldSHA, "2.0.1", oldSHA)

	if err := e.run(false, "", "update"); err != nil {
		t.Fatal(err)
	}
	doc := gitIn(t, e.bare, "show", "hotfix/fix-totals:CHANGELOG.md")
	if !strings.Contains(doc, "## 1.2.5") || strings.Contains(doc, "## 2.0.2") {
		t.Errorf("CHANGELOG.md = %q", doc)
	}
}

func TestStartSupportSaysItCouldNotReadTheCheckAndStillPublishes(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgDevelop] = "HTTP 404"
	e.pages["repos/acme/gh-mate/contents/.github/workflows/gitflow.yml?ref=support%2F1.2"] = "HTTP 500"
	supportTags(t, e, "1.2.0")
	if err := e.run(false, "", "start", "support", "1.2"); err != nil {
		t.Fatal(err)
	}
	if !e.remoteHas(t, "support/1.2") || !strings.Contains(e.errOut.String(), "could not read .github/workflows/gitflow.yml") {
		t.Errorf("stderr = %q", e.errOut)
	}
}
