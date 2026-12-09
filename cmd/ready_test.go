package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"gh-mate/internal/ghapi"
	"strings"
	"testing"
)

func TestReadyTakesTheDraftOfTheCurrentBranchOutOfDraftAndSendsTheIDAsAVariable(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	if err := e.run(false, "", "ready"); err != nil {
		t.Fatal(err)
	}
	if len(e.gqls) != 1 || e.gqls[0] != "map[id:PR_node1]" {
		t.Errorf("gqls = %v", e.gqls)
	}
	if !strings.Contains(e.out.String(), "ready for review") {
		t.Errorf("output = %q", e.out)
	}
}

func TestReadyOnAPRThatIsAlreadyReadyChangesNothing(t *testing.T) {
	e, _ := finishEnv(t)
	if err := e.run(false, "", "ready"); err != nil {
		t.Fatal(err)
	}
	if len(e.gqls) != 0 {
		t.Errorf("nothing to do, nothing sent: %v", e.gqls)
	}
	if !strings.Contains(e.out.String(), "already") {
		t.Errorf("output = %q", e.out)
	}
}

func TestReadyRefusesAPRThatIsNotOpenAndReportsAnAPIFailure(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[prPath] = strings.Replace(openPR(featBranch, "develop", tip, true), `"state":"open"`, `"state":"closed","merged":true`, 1)
	if err := e.run(false, "", "ready", "--pr", "7"); err == nil || len(e.gqls) != 0 {
		t.Errorf("a merged PR cannot be made ready: %v %v", err, e.gqls)
	}
	e, tip = finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.gqlErr = errors.New("boom")
	if err := e.run(false, "", "ready"); err == nil {
		t.Error("the API failure must be returned")
	}
}

func TestReadyDryRunSaysWhatItWouldDoAndSendsNothing(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	if err := e.run(false, "", "ready", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if len(e.gqls) != 0 {
		t.Errorf("a dry run sends nothing: %v", e.gqls)
	}
	if out := e.out.String(); !strings.Contains(out, "Would mark PR #7 ready for review") || !strings.Contains(out, dryRunDone) {
		t.Errorf("output = %q", out)
	}
}

// readyDoc runs ready --json and decodes what it printed to stdout.
func readyDoc(t *testing.T, e *startEnv, args ...string) map[string]any {
	t.Helper()
	if err := e.run(false, "", append([]string{"ready", "--json"}, args...)...); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout must be one JSON document: %v\n%s", err, e.out)
	}
	return doc
}

func TestReadyJSONSaysThatThePRWasMadeReady(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	doc := readyDoc(t, e)
	pr, _ := doc["pull_request"].(map[string]any)
	if doc["schema"] != float64(1) || doc["action"] != "marked_ready" || doc["ready"] != true ||
		pr["number"] != float64(7) || pr["head"] != featBranch || pr["base"] != "develop" || pr["url"] == "" {
		t.Errorf("doc = %v", doc)
	}
	if len(e.gqls) != 1 {
		t.Errorf("the PR must still be made ready: %v", e.gqls)
	}
}

func TestReadyJSONOnAPRThatIsAlreadyReadyAndOnADryRun(t *testing.T) {
	e, _ := finishEnv(t)
	doc := readyDoc(t, e)
	if doc["action"] != "already_ready" || doc["ready"] != true || len(e.gqls) != 0 {
		t.Errorf("doc = %v gqls = %v", doc, e.gqls)
	}
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	doc = readyDoc(t, e, "--dry-run")
	if doc["action"] != "would_mark_ready" || doc["ready"] != false || len(e.gqls) != 0 {
		t.Errorf("a dry run says what it would do and sends nothing: doc = %v gqls = %v", doc, e.gqls)
	}
}

func TestReadyJSONPrintsNothingWhenItFails(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[prPath] = strings.Replace(openPR(featBranch, "develop", tip, true), `"state":"open"`, `"state":"closed","merged":true`, 1)
	if err := e.run(false, "", "ready", "--json", "--pr", "7"); err == nil || e.out.Len() != 0 {
		t.Errorf("a failed read prints no document: %v %q", err, e.out)
	}
	e, tip = finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.gqlErr = errors.New("boom")
	if err := e.run(false, "", "ready", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("an API failure prints no document: %v %q", err, e.out)
	}
}

func TestReadyJSONCleansWhatComesFromOutside(t *testing.T) {
	var out bytes.Buffer
	pr := ghapi.PullRequest{Number: 7, Head: "feature/x", Base: "develop", URL: "https://example.test/\u009b\u001b[2J"}
	if err := renderReadyJSON(&out, pr, readyMarked); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\u009b\u001b") {
		t.Errorf("control characters must not reach the terminal: %q", out.String())
	}
}
