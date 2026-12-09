package cmd

import (
	"strings"
	"testing"
)

func TestAbortJSONSaysWhatWasDoneAndAsksOnStderr(t *testing.T) {
	e, _ := abortEnv(t)
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "not pushed")
	if err := e.run(true, "y\n", "abort", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	pr := sub(t, doc, "pull_request")
	if doc["schema"] != float64(1) || doc["dry_run"] != false || doc["branch"] != featBranch || doc["base"] != "develop" ||
		pr["number"] != float64(7) || doc["pr_closed"] != true || doc["remote_branch_deleted"] != true ||
		doc["local_branch_deleted"] != true || doc["unpushed_commits"] != float64(1) {
		t.Errorf("doc = %v", doc)
	}
	if w, ok := doc["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings is an empty list, never null: %v", doc["warnings"])
	}
	if !strings.Contains(e.errOut.String(), "Delete the branch") || !strings.Contains(e.errOut.String(), "PR #7 closed") {
		t.Errorf("the question and the progress go to stderr: %q", e.errOut)
	}
}

func TestAbortJSONPrintsNothingWhenItDoesNotGoAhead(t *testing.T) {
	e, _ := abortEnv(t)
	if err := e.run(true, "n\n", "abort", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("a declined abort prints no document: %v %q", err, e.out)
	}
	e, _ = abortEnv(t)
	if err := e.run(false, "", "abort", "--json"); err == nil || e.out.Len() != 0 || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal --yes is still needed: %v %q", err, e.out)
	}
}

func TestAbortJSONDryRunChangesNothingAndSaysSo(t *testing.T) {
	e, _ := abortEnv(t)
	if err := e.run(true, "", "abort", "--json", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["dry_run"] != true || doc["pr_closed"] != false || doc["remote_branch_deleted"] != false || doc["local_branch_deleted"] != false {
		t.Errorf("doc = %v", doc)
	}
	untouched(t, e)
}

func TestAbortJSONStillPrintsTheDocumentWhenAStepFailsAfterThePRWasClosed(t *testing.T) {
	e, _ := abortEnv(t)
	refuseRemoteDelete(t, e)
	if err := e.run(true, "y\n", "abort", "--json", "--yes"); err == nil {
		t.Fatal("the refused delete is still an error")
	}
	doc := finishDoc(t, e)
	warnings, _ := doc["warnings"].([]any)
	if doc["pr_closed"] != true || doc["remote_branch_deleted"] != false || doc["local_branch_deleted"] != false ||
		len(warnings) != 1 || !strings.Contains(warnings[0].(string), "run gh mate abort again") {
		t.Errorf("what was done is still worth knowing, and what is left is in warnings: %v", doc)
	}
}

func TestAbortJSONCleansWhatComesFromOutside(t *testing.T) {
	var out strings.Builder
	doc := newAbortJSON("feature/x", "develop")
	doc.PullRequest = &abortJSONPR{Number: 7, URL: "https://example.test/\u009b\u001b[2J"}
	doc.Warnings = []string{"kept \u009b"}
	if err := renderAbortJSON(&out, doc); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\u009b\u001b") {
		t.Errorf("control characters must not reach the terminal: %q", out.String())
	}
}

func TestUpdateJSONSaysTheStrategyItUsed(t *testing.T) {
	for _, c := range []struct {
		draft  bool
		action string
	}{{true, "rebased"}, {false, "merged"}} {
		e := updateEnv(t, c.draft)
		if err := e.run(false, "", "update", "--json"); err != nil {
			t.Fatal(err)
		}
		doc := finishDoc(t, e)
		if doc["schema"] != float64(1) || doc["dry_run"] != false || doc["branch"] != featBranch || doc["target"] != "develop" ||
			doc["action"] != c.action || doc["unpushed"] != false {
			t.Errorf("draft=%v: doc = %v", c.draft, doc)
		}
		if !strings.Contains(e.errOut.String(), "origin/develop") {
			t.Errorf("the progress goes to stderr: %q", e.errOut)
		}
	}
}

func TestUpdateJSONSaysWhenNothingWasNeededAndACommitIsStillToBePushed(t *testing.T) {
	e := updateEnv(t, false)
	gitIn(t, e.dir, "fetch", "-q", "origin")
	gitIn(t, e.dir, "merge", "-q", "--no-edit", "origin/develop")
	if err := e.run(false, "", "update", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := finishDoc(t, e)
	if doc["action"] != "up_to_date" || doc["unpushed"] != true {
		t.Errorf("doc = %v", doc)
	}
}

func TestUpdateJSONDryRunSaysWhatItWouldDoAndChangesNothing(t *testing.T) {
	for _, c := range []struct {
		draft  bool
		action string
	}{{true, "would_rebase"}, {false, "would_merge"}} {
		e := updateEnv(t, c.draft)
		tip, before := gitIn(t, e.dir, "rev-parse", "HEAD"), e.originTip(t, featBranch)
		if err := e.run(false, "", "update", "--json", "--dry-run"); err != nil {
			t.Fatal(err)
		}
		doc := finishDoc(t, e)
		if doc["dry_run"] != true || doc["action"] != c.action {
			t.Errorf("draft=%v: doc = %v", c.draft, doc)
		}
		if gitIn(t, e.dir, "rev-parse", "HEAD") != tip || e.originTip(t, featBranch) != before {
			t.Errorf("draft=%v: a dry run changes nothing", c.draft)
		}
	}
}

func TestUpdateJSONPrintsNothingOnAConflict(t *testing.T) {
	for _, draft := range []bool{true, false} {
		e := updateEnv(t, draft)
		e.serverCommit(t, "develop", "work.txt", "conflicting")
		err := e.run(false, "", "update", "--json")
		if err == nil || e.out.Len() != 0 || !strings.Contains(err.Error(), "--abort") {
			t.Errorf("draft=%v: a conflict is an error with the way out in it, and no document: %v %q", draft, err, e.out)
		}
	}
}
