package cmd

import (
	"strings"
	"testing"
)

const staleDoc = "# Changelog\n\n## 2.0.1 - 2026-12-01\n\n### Fixes\n- hotfix/crash (#7)\n"

// Another hotfix took 2.0.1 first: the section no longer says where this one goes.
func TestFinishAndCheckRefuseAHotfixListedUnderATaggedVersion(t *testing.T) {
	for _, command := range []string{"check", "finish"} {
		for tags, stale := range map[string]bool{tagRefs("2.0.1", oldSHA): true, tagRefs("2.0.0", oldSHA): false} {
			e := newStartEnv(t)
			tip := e.workBranch(t, "hotfix/crash", "main")
			pr := openPR("hotfix/crash", "main", tip, false, "release-type/patch")
			e.pages[e.prList("hotfix/crash")] = "[" + pr + "]"
			e.pages[prPath] = pr
			e.pages[cfgMain] = "HTTP 404"
			e.pages[allTags] = tags
			e.pages["repos/acme/gh-mate/contents/CHANGELOG.md?ref="+tip] = base64File(staleDoc)
			e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, approval(tip))
			args := []string{command}
			if command == "finish" {
				args = append(args, "--dry-run")
			}
			_ = e.run(false, "", args...)
			if got := strings.Contains(e.out.String(), "[changelog]"); got != stale {
				t.Errorf("%s stale=%v:\n%s%s", command, stale, e.out, e.errOut)
			}
		}
	}
}

func TestStartAgainMovesTheSectionOfAHotfixToTheNextVersion(t *testing.T) {
	e := hotfixEnv(t, "", allTags, tagRefs("2.0.0", oldSHA))
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	e.openHotfix("release-type/patch")
	e.pages[allTags] = tagRefs("2.0.1", oldSHA)
	if err := e.run(false, "", "start", "hotfix", "crash"); err != nil {
		t.Fatal(err)
	}
	doc := gitIn(t, e.bare, "show", "hotfix/crash:CHANGELOG.md")
	if want := "# Changelog\n\n## 2.0.2 - 2026-12-06\n\n### Fixes\n- hotfix/crash (#6)"; doc != want {
		t.Errorf("CHANGELOG.md = %q", doc)
	}
}
