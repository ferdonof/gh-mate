package cmd

import (
	"fmt"
	"strings"
	"testing"
)

const (
	protectMain    = "repos/acme/gh-flow/branches/main/protection"
	protectDevelop = "repos/acme/gh-flow/branches/develop/protection"
	workflowOnMain = "repos/acme/gh-flow/contents/.github/workflows/gitflow.yml?ref=main"
	workflowOnDev  = "repos/acme/gh-flow/contents/.github/workflows/gitflow.yml?ref=develop"
)

// protectEnv has main and develop, neither protected, and the CI check merged
// into develop only.
func protectEnv(t *testing.T) *startEnv {
	e := newStartEnv(t)
	e.pages[protectMain], e.pages[protectDevelop] = "HTTP 404", "HTTP 404"
	e.pages[workflowOnMain] = "HTTP 404"
	e.pages[workflowOnDev] = base64File(fmt.Sprintf(workflow, rev))
	e.putPages = map[string]string{protectMain: "", protectDevelop: ""}
	return e
}

// A required check that a branch cannot run would block every pull request
// into it, so it is only required where the workflow is.
func TestInitProtectRequiresAPRAndTheCheckOnlyWhereItCanRun(t *testing.T) {
	e := protectEnv(t)
	if err := e.run(false, "", "init", "--login", "alice", "--protect"); err != nil {
		t.Fatal(err)
	}
	body := func(checks string) string {
		return `{"allow_deletions":false,"allow_force_pushes":false,"enforce_admins":true,"required_pull_request_reviews":{"required_approving_review_count":0},"required_status_checks":` + checks + `,"restrictions":null}`
	}
	want := []string{
		protectMain + " " + body("null"),
		protectDevelop + " " + body(`{"contexts":["check"],"strict":false}`),
	}
	if fmt.Sprint(e.puts) != fmt.Sprint(want) {
		t.Errorf("puts = %v\nwant %v", e.puts, want)
	}
	if !strings.Contains(e.out.String(), "main is protected without the check") {
		t.Errorf("must say what is missing: %s", e.out)
	}
}

// PUT replaces the whole protection: one that exists is never touched.
func TestInitProtectNeverReplacesAProtection(t *testing.T) {
	e := protectEnv(t)
	e.pages[protectMain], e.pages[protectDevelop] = "{}", "{}"
	if err := e.run(false, "", "init", "--login", "alice", "--protect"); err != nil {
		t.Fatal(err)
	}
	if len(e.puts) != 0 {
		t.Errorf("puts = %v", e.puts)
	}
}

func TestInitProtectSaysTheRulesAreAdvisoryWhenGitHubRefuses(t *testing.T) {
	for name, refuse := range map[string]func(e *startEnv){
		"reading": func(e *startEnv) { e.pages[protectMain], e.pages[protectDevelop] = "HTTP 403", "HTTP 403" },
		"writing": func(e *startEnv) { e.putPages[protectMain], e.putPages[protectDevelop] = "HTTP 403", "HTTP 404" },
	} {
		t.Run(name, func(t *testing.T) {
			e := protectEnv(t)
			refuse(e)
			if err := e.run(false, "", "init", "--login", "alice", "--protect"); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(e.out.String(), "advisory only") {
				t.Errorf("output: %s", e.out)
			}
		})
	}
}

func TestInitProtectWritesNothingWhenTheStateIsUnknown(t *testing.T) {
	e := protectEnv(t)
	e.pages[protectMain] = "HTTP 500"
	if err := e.run(false, "", "init", "--login", "alice", "--protect"); err == nil {
		t.Error("expected an error")
	}
	if len(e.puts) != 0 {
		t.Errorf("puts = %v", e.puts)
	}
}

func TestInitDoesNotProtectUnlessAccepted(t *testing.T) {
	e := protectEnv(t)
	if err := e.run(true, "y\nn\nn\nn\n", "init"); err != nil {
		t.Fatal(err)
	}
	if len(e.puts) != 0 || !strings.Contains(e.out.String(), "Protect main and develop") {
		t.Errorf("asked and declined: puts=%v out=%s", e.puts, e.out)
	}
}
