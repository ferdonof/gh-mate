package cmd

import (
	"net/url"
	"strings"
	"testing"
)

func (e *startEnv) allPRs(branch string) string {
	q := url.Values{"head": {"acme:" + branch}, "state": {"all"}, "per_page": {"100"}}
	return "repos/acme/gh-mate/pulls?" + q.Encode()
}

func TestStatusShowsTypeRouteChecksReviewAndPosition(t *testing.T) {
	e, _ := finishEnv(t)
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	for _, w := range []string{featBranch, "feature", "from develop", "into develop", "#7", "ready for review", "pull/7", "1 passed", "approved by 1", "1 ahead, 0 behind origin/develop"} {
		if !strings.Contains(out, w) {
			t.Errorf("status lacks %q:\n%s", w, out)
		}
	}
	if len(e.puts)+len(e.posts)+len(e.patches)+len(e.gqls) != 0 {
		t.Error("status only reads")
	}
}

func TestStatusReportsADraftWithFailingChecksAndRequestedChanges(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.serveGate(tip, `{"total_count":3,"check_runs":[{"name":"a","status":"completed","conclusion":"failure"},{"name":"b","status":"in_progress","conclusion":null},{"name":"c","status":"completed","conclusion":"success"}]}`,
		`{"total_count":0,"statuses":[]}`, `[{"user":{"login":"bob"},"state":"CHANGES_REQUESTED"}]`)
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	for _, w := range []string{"draft", "1 passed, 1 failed, 1 running", `changes requested by "bob"`} {
		if !strings.Contains(out, w) {
			t.Errorf("status lacks %q:\n%s", w, out)
		}
	}
}

func TestStatusWithoutAPRSaysSoAndStillExplainsTheBranch(t *testing.T) {
	e := newStartEnv(t)
	e.workBranch(t, featBranch, "develop")
	e.pages[e.prList(featBranch)] = "[]"
	e.pages[e.allPRs(featBranch)] = "[]"
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if !strings.Contains(out, "no open or merged pull request") || !strings.Contains(out, "from develop") {
		t.Errorf("out = %q", out)
	}
}

func TestStatusOnABranchOutsideTheModelExplainsTheExpectedForm(t *testing.T) {
	e := newStartEnv(t)
	gitIn(t, e.dir, "switch", "-q", "-c", "scratch")
	err := e.run(false, "", "status")
	if err == nil || !strings.Contains(err.Error(), "<type>/<name>") {
		t.Errorf("err = %v", err)
	}
}

func TestStatusWarnsWhileAMergedReleaseHasNoTag(t *testing.T) {
	e, branch := releaseFinish(t)
	// the PR was merged from the web UI: nothing was tagged
	e.pages[e.prList(branch)] = "[]"
	e.pages[e.allPRs(branch)] = "[" + mergedPR(branch, "release-type/minor") + "]"
	e.pages[changelogAt(mergeSHA)] = "HTTP 404"
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if !strings.Contains(out, "merged") || !strings.Contains(out, "billing/1.5.0 does not exist") || !strings.Contains(out, "gh mate tag --pr 7") {
		t.Errorf("the missing tag must be called out:\n%s", out)
	}

	if !strings.Contains(out, "ahead, ") || !strings.Contains(out, "behind origin/main") {
		t.Errorf("a merged branch still shows its position:\n%s", out)
	}

	e, branch = releaseFinish(t)
	e.pages[e.prList(branch)] = "[]"
	e.pages[e.allPRs(branch)] = "[" + mergedPR(branch, "release-type/minor") + "]"
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.out.String(), "does not exist") || !strings.Contains(e.out.String(), "billing/1.5.0") {
		t.Errorf("a tagged release has no warning:\n%s", e.out)
	}
}

func TestStatusKeepsTheLocalPositionWhenTheAPIFails(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, "HTTP 500", "HTTP 500", "HTTP 500")
	if err := e.run(false, "", "status"); err == nil {
		t.Fatal("an unreadable gate must fail")
	}
	if !strings.Contains(e.out.String(), "1 ahead, 0 behind origin/develop") {
		t.Errorf("the position does not depend on the API:\n%s", e.out)
	}
}

// check and finish refuse a PR that goes to the wrong branch; status must say so
// too, instead of describing the route the branch should have.
func TestStatusFlagsAPullRequestThatGoesToTheWrongBranch(t *testing.T) {
	e, _ := finishEnv(t)
	key := e.prList(featBranch)
	e.pages[key] = strings.Replace(e.pages[key], `"base":{"ref":"develop"`, `"base":{"ref":"main"`, 1)
	if !strings.Contains(e.pages[key], `"ref":"main"`) {
		t.Skip("fixture shape changed")
	}
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if !strings.Contains(out, `PR #7 goes into "main", but a feature branch goes into develop`) {
		t.Errorf("status does not flag the wrong target:\n%s", out)
	}
}
