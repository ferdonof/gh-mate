package cmd

import (
	"strings"
	"testing"
)

// require serves the rules of branch: the required contexts of its classic
// protection (comma separated) and the answer of the rulesets endpoint.
func (e *startEnv) require(branch, classic, rules string) {
	var contexts, checks []string
	for _, name := range strings.Split(classic, ",") {
		if name != "" {
			contexts = append(contexts, `"`+name+`"`)
			checks = append(checks, `{"context":"`+name+`","app_id":null}`)
		}
	}
	e.pages["repos/acme/gh-mate/branches/"+branch] = `{"protection":{"required_status_checks":{"contexts":[` +
		strings.Join(contexts, ",") + `],"checks":[` + strings.Join(checks, ",") + `]}}}`
	e.pages["repos/acme/gh-mate/rules/branches/"+branch+"?per_page=100"] = rules
}

const deployRule = `[{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"deploy"}]}}]`

func TestFinishRefusesWithoutTheRequiredChecksOfTheTarget(t *testing.T) {
	for name, args := range map[string][]string{
		"real":      {"finish"},
		"dry run":   {"finish", "--dry-run"},
		"no checks": {"finish", "--no-checks"},
	} {
		t.Run(name, func(t *testing.T) {
			e, tip := finishEnv(t)
			if name == "no checks" {
				e.serveGate(tip, `{"total_count":0,"check_runs":[]}`, `{"total_count":0,"statuses":[]}`, approval(tip))
			}
			e.require("develop", "unit", deployRule)
			if err := e.run(false, "", args...); err == nil {
				t.Fatal("must stop", e.out.String())
			}
			for _, w := range []string{`required check "unit" is missing`, `required check "deploy" is missing`} {
				if !strings.Contains(e.out.String(), w) {
					t.Errorf("output lacks %q:\n%s", w, e.out)
				}
			}
			if len(e.puts)+len(e.posts) != 0 || !e.onOrigin(t, featBranch) {
				t.Errorf("nothing may be written: %v %v", e.puts, e.posts)
			}
		})
	}
}

func TestFinishStopsWhenTheRequiredChecksCannotBeRead(t *testing.T) {
	e, _ := finishEnv(t)
	e.require("develop", "", "HTTP 403 Resource not accessible by integration")
	if err := e.run(false, "", "finish"); err == nil || len(e.puts) != 0 {
		t.Errorf("an unreadable rule is not no rule: %v %v", err, e.puts)
	}
}

func TestFinishWorksWhereThePlanHasNoBranchRules(t *testing.T) {
	e, _ := finishEnv(t)
	e.require("develop", "", "HTTP 403 Upgrade to GitHub Pro or make this repository public to enable this feature.")
	if err := e.run(false, "", "finish"); err != nil {
		t.Fatal(err)
	}
	if len(e.puts) != 1 {
		t.Errorf("puts = %v", e.puts)
	}
}

func TestStatusShowsTheRequiredChecksThatAreMissingOrNotPassed(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, `{"total_count":2,"check_runs":[{"name":"build","status":"completed","conclusion":"success"},{"name":"unit","status":"completed","conclusion":"failure"}]}`,
		`{"total_count":0,"statuses":[]}`, approval(tip))
	e.require("develop", "build,unit", deployRule)
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	for _, w := range []string{`required check "unit" did not pass`, `required check "deploy" is missing`} {
		if !strings.Contains(out, w) {
			t.Errorf("status lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, `"build"`) {
		t.Errorf("a passed required check is not listed:\n%s", out)
	}
}

func TestStatusFailsButStillShowsTheRestWhenTheRulesCannotBeRead(t *testing.T) {
	e, _ := finishEnv(t)
	e.require("develop", "", "HTTP 500")
	if err := e.run(false, "", "status"); err == nil {
		t.Fatal("an unreadable rule must fail")
	}
	for _, w := range []string{"1 passed", "approved by 1", "1 ahead"} {
		if !strings.Contains(e.out.String(), w) {
			t.Errorf("status lacks %q:\n%s", w, e.out)
		}
	}
}
