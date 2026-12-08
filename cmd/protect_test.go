package cmd

import (
	"fmt"
	"strings"
	"testing"
)

const (
	protectMain    = "repos/acme/gh-mate/branches/main/protection"
	protectDevelop = "repos/acme/gh-mate/branches/develop/protection"
	workflowOnMain = "repos/acme/gh-mate/contents/.github/workflows/gitflow.yml?ref=main"
	workflowOnDev  = "repos/acme/gh-mate/contents/.github/workflows/gitflow.yml?ref=develop"
	passedRuns     = "repos/acme/gh-mate/actions/workflows/gitflow.yml/runs?status=success&per_page=1"
)

// protectEnv has main and develop, neither protected, and the CI check merged
// into develop only, where it has already passed.
func protectEnv(t *testing.T) *startEnv {
	e := newStartEnv(t)
	e.pages[protectMain], e.pages[protectDevelop] = "HTTP 404", "HTTP 404"
	e.pages[workflowOnMain] = "HTTP 404"
	e.pages[workflowOnDev] = base64File(fmt.Sprintf(workflow, rev))
	e.pages[passedRuns] = `{"total_count":1}`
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
	if !strings.Contains(e.out.String(), "main is protected without the check, because the CI workflow is not on it yet; once it is there and has passed, add the check") {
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

// Only the workflow gh mate writes is known to report the check on every pull
// request: an edited one may rename the job or filter the branches.
func TestInitProtectDoesNotRequireTheCheckOfAnEditedWorkflow(t *testing.T) {
	written := fmt.Sprintf(workflow, rev)
	for name, edited := range map[string]string{
		"renamed job":   strings.Replace(written, "  check:\n", "  check:\n    name: Gitflow\n", 1),
		"branch filter": strings.Replace(written, "  pull_request:\n", "  pull_request:\n    branches: [main]\n", 1),
		"not pinned":    fmt.Sprintf(workflow, "v1"),
	} {
		t.Run(name, func(t *testing.T) {
			e := protectEnv(t)
			e.pages[workflowOnDev] = base64File(edited)
			if err := e.run(false, "", "init", "--login", "alice", "--protect"); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(strings.Join(e.puts, "\n"), `"contexts"`) {
				t.Errorf("no check may be required: %v", e.puts)
			}
		})
	}
}

// The workflow can be on a branch and still never report: a private action
// does not resolve from a public repository. Only a run that passed shows that
// requiring the check will not lock the branch.
func TestInitProtectDoesNotRequireACheckThatNeverPassed(t *testing.T) {
	for name, answer := range map[string]string{"no passing run": `{"total_count":0}`, "unknown workflow": "HTTP 404"} {
		t.Run(name, func(t *testing.T) {
			e := protectEnv(t)
			e.pages[passedRuns] = answer
			if err := e.run(false, "", "init", "--login", "alice", "--protect"); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(strings.Join(e.puts, "\n"), `"contexts"`) {
				t.Errorf("no check may be required: %v", e.puts)
			}
			if !strings.Contains(e.out.String(), "develop is protected without the check, because the CI workflow has never passed in this repository; once it has, add the check \"check\" to its rule") {
				t.Errorf("must say why: %s", e.out)
			}
		})
	}
}

func TestInitProtectWritesNoRuleWhenTheRunsCannotBeRead(t *testing.T) {
	e := protectEnv(t)
	e.pages[passedRuns] = "HTTP 500"
	if err := e.run(false, "", "init", "--login", "alice", "--protect"); err == nil {
		t.Error("expected an error")
	}
	if strings.Contains(strings.Join(e.puts, "\n"), protectDevelop) {
		t.Errorf("puts = %v", e.puts)
	}
}

// A refusal on one branch says which one, and does not deny what was done.
func TestInitProtectReportsARefusalPerBranch(t *testing.T) {
	e := protectEnv(t)
	e.putPages[protectDevelop] = "HTTP 403"
	if err := e.run(false, "", "init", "--login", "alice", "--protect"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if !strings.Contains(out, "main is protected") || !strings.Contains(out, "develop was not protected") || strings.Contains(out, "main was not protected") {
		t.Errorf("output: %s", out)
	}
}

// A failed protection must not leave a master repository undeclared.
func TestInitProtectFailureStillDeclaresMaster(t *testing.T) {
	e := setupEnv(t)
	gitIn(t, e.bare, "branch", "-m", "main", "master")
	gitIn(t, e.bare, "symbolic-ref", "HEAD", "refs/heads/master")
	gitIn(t, e.dir, "fetch", "-q", "--prune", "origin")
	e.pages["repos/acme/gh-mate/branches/master/protection"] = "HTTP 500"
	if err := e.run(false, "", "init", "--login", "alice", "--develop", "--protect"); err == nil {
		t.Error("expected an error")
	}
	if !strings.Contains(read(t, e, ".gh-mate"), "main = master") {
		t.Errorf(".gh-mate = %q", read(t, e, ".gh-mate"))
	}
}
