package cmd

import (
	"strings"
	"testing"
)

func TestStartJSONSaysTheBranchAndThePRItCreated(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/proj-31-login")
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, "feature/proj-31-login", "develop")
	if err := e.run(false, "", "start", "feature/proj", "31", "login", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	pr := sub(t, doc, "pull_request")
	if doc["schema"] != float64(1) || doc["dry_run"] != false || doc["kind"] != "feature" || doc["branch"] != "feature/proj-31-login" ||
		doc["base"] != "develop" || doc["target"] != "develop" || doc["branch_only"] != false || doc["resumed"] != false ||
		pr["number"] != float64(9) || pr["created"] != true || pr["draft"] != true || !strings.Contains(pr["url"].(string), "pull/9") {
		t.Errorf("doc = %v", doc)
	}
	if doc["version"] != nil || doc["previous_tag"] != nil || doc["service"] != nil || doc["auto_reason"] != nil {
		t.Errorf("what does not apply to a feature is null: %v", doc)
	}
	if w, ok := doc["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings is an empty list, never null: %v", doc["warnings"])
	}
	if !strings.Contains(e.errOut.String(), "Branch feature/proj-31-login (created from develop)") {
		t.Errorf("the progress goes to stderr: %q", e.errOut)
	}
}

func TestStartJSONOfARerunSaysItResumedAndDidNotCreateThePR(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/proj-31-login")
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, "feature/proj-31-login", "develop")
	if err := e.run(false, "", "start", "feature/proj", "31", "login"); err != nil {
		t.Fatal(err)
	}
	e.pages[e.prList("feature/proj-31-login")] = "[" + prJSON(9, "feature/proj-31-login", "develop") + "]"
	e.out.Reset()
	if err := e.run(false, "", "start", "feature/proj", "31", "login", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if pr := sub(t, doc, "pull_request"); doc["resumed"] != true || pr["created"] != false || pr["number"] != float64(9) {
		t.Errorf("doc = %v", doc)
	}
}

func TestStartJSONOfAnAutoReleaseSaysTheVersionAndWhy(t *testing.T) {
	e, _ := releaseWithHistory(t)
	if err := e.run(false, "", "start", "release", "billing", "auto", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	warnings, _ := doc["warnings"].([]any)
	if doc["kind"] != "release" || doc["branch"] != "release/billing-1.1.0" || doc["target"] != "main" || doc["version"] != "1.1.0" ||
		doc["previous_tag"] != "billing/1.0.0" || doc["service"] != "billing" ||
		!strings.HasPrefix(doc["auto_reason"].(string), "auto: minor (2 PRs since billing/1.0.0") {
		t.Errorf("doc = %v", doc)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "no pull request") {
		t.Errorf("the note that goes to stderr is also in the document: %v", warnings)
	}
}

func TestStartJSONBranchOnlyHasNoPRAndNothingLeavesTheClone(t *testing.T) {
	e := newStartEnv(t)
	const branch = "feature/crear-sistema-login"
	e.serve(branch)
	if err := e.run(false, "", "start", "feature/crear", "sistema", "login", "--branch-only", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["branch_only"] != true || doc["pull_request"] != nil || doc["resumed"] != false || doc["branch"] != branch || len(e.posts) != 0 || e.remoteHas(t, branch) {
		t.Errorf("doc = %v posts = %v", doc, e.posts)
	}
}

func TestStartJSONStillPrintsTheDocumentWhenThePRCannotBeCreatedAfterThePush(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/bump-deps")
	e.postPages["repos/acme/gh-mate/pulls"] = "HTTP 500"
	if err := e.run(false, "", "start", "chore", "bump-deps", "--json"); err == nil {
		t.Fatal("a failed PR creation is still an error")
	}
	doc := finishDoc(t, e)
	warnings, _ := doc["warnings"].([]any)
	if doc["branch"] != "chore/bump-deps" || doc["pull_request"] != nil || doc["resumed"] != false || !e.remoteHas(t, "chore/bump-deps") ||
		len(warnings) == 0 || !strings.Contains(warnings[len(warnings)-1].(string), "run the same command again") {
		t.Errorf("the branch is pushed and the document must say so: %v", doc)
	}
}

func TestStartJSONPrintsNothingWhenItStopsBeforeChangingAnything(t *testing.T) {
	e := newStartEnv(t)
	if err := e.run(false, "", "start", "nonsense", "x", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("bad input prints no document: %v %q", err, e.out)
	}
	e, _ = releaseWithHistory(t)
	e.pages["repos/acme/gh-mate/git/matching-refs/tags/billing/"] = `[]`
	if err := e.run(false, "", "start", "release", "billing", "minor", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("a release with nothing to build on prints no document: %v %q", err, e.out)
	}
}

func TestStartJSONDryRunChangesNothingAndSaysSo(t *testing.T) {
	e := newStartEnv(t)
	e.serve("feature/proj-31-login")
	if err := e.run(false, "", "start", "feature/proj", "31", "login", "--json", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["dry_run"] != true || doc["resumed"] != nil || doc["pull_request"] != nil || len(e.posts) != 0 || e.remoteHas(t, "feature/proj-31-login") {
		t.Errorf("doc = %v posts = %v", doc, e.posts)
	}
}

func TestStartJSONCleansWhatComesFromOutside(t *testing.T) {
	var out strings.Builder
	doc := newStartJSON("feature", "feature/x\u009b", "develop", "develop")
	doc.PullRequest = &startJSONPR{Number: 9, URL: "https://example.test/\u009b\u001b[2J"}
	doc.Warnings = []string{"note \u009b"}
	version := "1.0.0\u009b"
	doc.Version = &version
	if err := renderStartJSON(&out, doc); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\u009b\u001b") {
		t.Errorf("control characters must not reach the terminal: %q", out.String())
	}
}

func TestStartJSONOfAHotfixSaysTheVersionItLearnedFromTheTags(t *testing.T) {
	e := newStartEnv(t)
	e.pages[cfgMain] = "HTTP 404"
	e.serve("hotfix/ops-9-crash")
	base := gitIn(t, e.dir, "rev-parse", "HEAD")
	e.pages["repos/acme/gh-mate/git/matching-refs/tags/"] = `[{"ref":"refs/tags/1.2.0","object":{"sha":"` + base + `","type":"commit"}}]`
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(6, "hotfix/ops-9-crash", "main")
	e.postPages["repos/acme/gh-mate/issues/6/labels"] = `[]`
	if err := e.run(false, "", "start", "hotfix", "ops", "9", "crash", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["kind"] != "hotfix" || doc["target"] != "main" || doc["version"] != "1.2.1" || doc["previous_tag"] != "1.2.0" {
		t.Errorf("doc = %v", doc)
	}
}
