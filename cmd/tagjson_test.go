package cmd

import (
	"strings"
	"testing"
)

func TestTagJSONSaysEachStepItDid(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	pr, sync := sub(t, doc, "pull_request"), sub(t, doc, "sync_pr")
	if doc["schema"] != float64(1) || doc["dry_run"] != false || pr["number"] != float64(7) || pr["head"] != "release/billing-1.5.0" ||
		doc["tag"] != "billing/1.5.0" || doc["tag_created"] != true || doc["github_release"] != "created" ||
		sync["number"] != float64(12) || sync["merged"] != false || !strings.Contains(sync["url"].(string), "pull/12") {
		t.Errorf("doc = %v", doc)
	}
	if p, ok := doc["pending"].([]any); !ok || len(p) != 0 {
		t.Errorf("pending is an empty list after a real run: %v", doc["pending"])
	}
	warnings, _ := doc["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "CHANGELOG") {
		t.Errorf("the warning that goes to stderr is also in the document: %v", doc["warnings"])
	}
	if !strings.Contains(e.errOut.String(), "Tag billing/1.5.0 created") {
		t.Errorf("the progress goes to stderr: %q", e.errOut)
	}
}

func TestTagJSONOfAFinishedReleaseSaysItAlreadyExisted(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.serveTagSteps(true, true, "["+prJSON(12, "automated/sync-billing-1.5.0", "develop")+"]")
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["tag_created"] != false || doc["github_release"] != "existed" || sub(t, doc, "sync_pr")["number"] != float64(12) || len(e.posts) != 0 {
		t.Errorf("doc = %v posts = %v", doc, e.posts)
	}
}

func TestTagJSONStillPrintsTheDocumentWhenAStepFailsAfterTheTagWasCreated(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	e.postPages[releasesPost] = "HTTP 500"
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err == nil {
		t.Fatal("a failed step is still an error")
	}
	doc := finishDoc(t, e)
	warnings, _ := doc["warnings"].([]any)
	if doc["tag"] != "billing/1.5.0" || doc["tag_created"] != true || doc["github_release"] != nil || doc["sync_pr"] != nil ||
		len(warnings) == 0 || !strings.Contains(warnings[len(warnings)-1].(string), "run gh mate tag again") {
		t.Errorf("what was created is still worth knowing, and what is left is in warnings: %v", doc)
	}
}

func TestTagJSONPrintsNothingWhenNothingWasChanged(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[prPath] = `{"number":7,"state":"open","merged":false,"head":{"ref":"release/billing-1.5.0"},"base":{"ref":"main"},"labels":[]}`
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("a PR that is not merged prints no document: %v %q", err, e.out)
	}
	e = tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.5.0", oldSHA)
	if err := e.run(false, "", "tag", "--pr", "7", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("a stale version prints no document: %v %q", err, e.out)
	}
}

func TestTagJSONDryRunSaysWhatIsLeftAndWritesNothing(t *testing.T) {
	e := tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA)
	e.serveTagSteps(false, false, "[]")
	if err := e.run(false, "", "tag", "--pr", "7", "--json", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	pending, _ := doc["pending"].([]any)
	if doc["dry_run"] != true || doc["tag"] != "billing/1.5.0" || doc["tag_created"] != false || doc["github_release"] != nil ||
		len(pending) != 3 || pending[0] != "tag" || pending[1] != "github_release" || pending[2] != "sync_pr" || len(e.posts) != 0 {
		t.Errorf("doc = %v posts = %v", doc, e.posts)
	}

	e = tagEnv(t, "release/billing-1.5.0", "release-type/minor")
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	e.serveTagSteps(true, true, "["+prJSON(12, "automated/sync-billing-1.5.0", "develop")+"]")
	if err := e.run(false, "", "tag", "--pr", "7", "--json", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	doc = finishDoc(t, e)
	if p, _ := doc["pending"].([]any); len(p) != 0 || doc["github_release"] != "existed" || sub(t, doc, "sync_pr")["number"] != float64(12) {
		t.Errorf("nothing is left to do: %v", doc)
	}
}

func TestTagJSONCleansWhatComesFromOutside(t *testing.T) {
	var out strings.Builder
	doc := newTagJSON(tagJSONPR{Number: 7, Head: "release/x", Base: "main", URL: "https://example.test/\u009b\u001b[2J"})
	doc.Tag = "billing/1.5.0\u009b"
	doc.SyncPR = &tagJSONSync{Number: 12, URL: "https://example.test/\u009b"}
	doc.Warnings = []string{"kept \u009b"}
	if err := renderTagJSON(&out, doc); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\u009b\u001b") {
		t.Errorf("control characters must not reach the terminal: %q", out.String())
	}
}
