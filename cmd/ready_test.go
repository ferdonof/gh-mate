package cmd

import (
	"errors"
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
