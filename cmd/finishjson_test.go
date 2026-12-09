package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// finishDoc decodes what finish --json printed to stdout, which must be one
// document and nothing else.
func finishDoc(t *testing.T, e *startEnv) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout must be one JSON document: %v\n%s", err, e.out)
	}
	return doc
}

func sub(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	m, ok := doc[key].(map[string]any)
	if !ok {
		t.Fatalf("%q must be an object: %v", key, doc)
	}
	return m
}

func TestFinishJSONSaysWhatWasDoneAndKeepsTheProgressOffStdout(t *testing.T) {
	e, _ := finishEnv(t)
	if err := e.run(false, "", "finish", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	pr, impact, local := sub(t, doc, "pull_request"), sub(t, doc, "release_impact"), sub(t, doc, "local")
	if doc["schema"] != float64(1) || doc["merged"] != true || doc["dry_run"] != false || doc["merge_method"] != "squash" ||
		pr["number"] != float64(7) || pr["head"] != featBranch || pr["base"] != "develop" {
		t.Errorf("doc = %v", doc)
	}
	if impact["level"] != "minor" || impact["label_written"] != false {
		t.Errorf("a feature moves minor and nothing was written: %v", impact)
	}
	if doc["remote_branch_deleted"] != true || doc["tag"] != nil || local["on_target"] != true || local["branch_deleted"] != true {
		t.Errorf("doc = %v", doc)
	}
	if w, ok := doc["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings is an empty list, never null: %v", doc["warnings"])
	}
	if !strings.Contains(e.errOut.String(), "merged into develop") {
		t.Errorf("the progress goes to stderr: %q", e.errOut)
	}
}

func TestFinishJSONSaysTheLabelItWrote(t *testing.T) {
	e, _ := bumpEnv(t)
	if err := e.run(false, "", "finish", "--json", "--major"); err != nil {
		t.Fatal(err)
	}
	impact := sub(t, finishDoc(t, e), "release_impact")
	if impact["level"] != "major" || impact["label_written"] != true {
		t.Errorf("impact = %v", impact)
	}
}

func TestFinishJSONOfAReleaseSaysTheTagAndHasNoImpact(t *testing.T) {
	e, _ := releaseFinish(t)
	if err := e.run(false, "", "finish", "--json", "--pr", "7"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["tag"] != "billing/1.5.0" || doc["merge_method"] != "merge" || sub(t, doc, "release_impact")["level"] != nil {
		t.Errorf("doc = %v", doc)
	}
}

func TestFinishJSONPrintsNothingWhenTheGateStopsIt(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.serveGate(tip, `{"total_count":1,"check_runs":[{"name":"build","status":"in_progress","conclusion":null}]}`, `{"total_count":0,"statuses":[]}`, `[]`)
	if err := e.run(false, "", "finish", "--json"); err == nil || e.out.Len() != 0 {
		t.Fatalf("a stop before the merge prints no document: %v %q", err, e.out)
	}
	if !strings.Contains(e.errOut.String(), "draft") || len(e.puts) != 0 {
		t.Errorf("what is missing goes to stderr and nothing is merged: %q %v", e.errOut, e.puts)
	}
}

func TestFinishJSONStillPrintsTheDocumentWhenTheTagFailsAfterTheMerge(t *testing.T) {
	e, _ := releaseFinish(t)
	e.postPages[refsPost] = "HTTP 500"
	if err := e.run(false, "", "finish", "--json", "--pr", "7"); err == nil {
		t.Fatal("a failed tag is still an error")
	}
	doc := finishDoc(t, e)
	warnings, _ := doc["warnings"].([]any)
	if doc["merged"] != true || doc["tag"] != nil || len(warnings) != 1 || !strings.Contains(warnings[0].(string), "gh mate tag --pr 7") {
		t.Errorf("the merge is done and the document must say how to finish: %v", doc)
	}
}

func TestFinishJSONSaysAWarningAndDoesNotFailWhenTheRemoteDeleteIsRefused(t *testing.T) {
	e, _ := finishEnv(t)
	refuseRemoteDelete(t, e)
	if err := e.run(false, "", "finish", "--json"); err != nil {
		t.Fatalf("the merge is done: %v", err)
	}
	doc := finishDoc(t, e)
	warnings, _ := doc["warnings"].([]any)
	if doc["remote_branch_deleted"] != false || len(warnings) != 1 || !strings.Contains(warnings[0].(string), "was kept") {
		t.Errorf("doc = %v", doc)
	}
}

func TestFinishJSONDryRunChangesNothingAndSaysSo(t *testing.T) {
	e, _ := finishEnv(t)
	if err := e.run(false, "", "finish", "--json", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["dry_run"] != true || doc["merged"] != false || len(e.puts)+len(e.posts) != 0 {
		t.Errorf("doc = %v puts %v posts %v", doc, e.puts, e.posts)
	}
	if !e.onOrigin(t, featBranch) {
		t.Error("a dry run deletes nothing")
	}
}

func TestFinishJSONCleansWhatComesFromOutside(t *testing.T) {
	var out strings.Builder
	doc := finishJSON{PullRequest: finishJSONPR{URL: "https://example.test/\u009b\u001b[2J"}, Warnings: []string{"kept \u009b"}}
	if err := renderFinishJSON(&out, doc); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\u009b\u001b") {
		t.Errorf("control characters must not reach the terminal: %q", out.String())
	}
}

// A tag that was already on the merge commit still counts when a later step fails.
func TestFinishJSONNamesATagThatAlreadyExistedWhenALaterStepFails(t *testing.T) {
	e, _ := releaseFinish(t)
	merge := e.onPut
	e.onPut = func(p string) {
		merge(p)
		sha := strings.Fields(gitIn(t, e.bare, "rev-parse", "main"))[0]
		e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", sha)
	}
	e.postPages[releasesPost] = "HTTP 500"
	if err := e.run(false, "", "finish", "--json", "--pr", "7"); err == nil {
		t.Fatal("a failed step is still an error")
	}
	if doc := finishDoc(t, e); doc["merged"] != true || doc["tag"] != "billing/1.5.0" {
		t.Errorf("the tag is there and the document must say so: %v", doc)
	}
}
