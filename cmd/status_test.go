package cmd

import (
	"encoding/json"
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

func TestStatusJSONPrintsOneDocumentWithTheStatusOfTheBranch(t *testing.T) {
	e, _ := finishEnv(t)
	if err := e.run(false, "", "status", "--json"); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Schema int `json:"schema"`
		Branch struct {
			Name   string  `json:"name"`
			Type   string  `json:"type"`
			Base   *string `json:"base"`
			Target string  `json:"target"`
		} `json:"branch"`
		PullRequest *struct {
			Number int    `json:"number"`
			State  string `json:"state"`
			URL    string `json:"url"`
			Base   string `json:"base"`
		} `json:"pull_request"`
		Checks *struct {
			Passed, Failed, Running int
			Items                   []struct{ Name, State string }
			Missing                 []string
		} `json:"checks"`
		Review *struct {
			Approvals          int      `json:"approvals"`
			ChangesRequestedBy []string `json:"changes_requested_by"`
		} `json:"review"`
		Position *struct{ Ahead, Behind int } `json:"position"`
		Tag      *struct{}                    `json:"tag"`
		Warnings []string                     `json:"warnings"`
	}
	dec := json.NewDecoder(strings.NewReader(e.out.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("stdout must be one JSON document: %v\n%s", err, e.out)
	}
	if dec.More() {
		t.Errorf("nothing may follow the document:\n%s", e.out)
	}
	if got.Schema != 1 || got.Branch.Name != featBranch || got.Branch.Type != "feature" || got.Branch.Target != "develop" ||
		got.Branch.Base == nil || *got.Branch.Base != "develop" {
		t.Errorf("branch = %+v, schema %d", got.Branch, got.Schema)
	}
	if got.PullRequest == nil || got.PullRequest.Number != 7 || got.PullRequest.State != "ready" || !strings.HasSuffix(got.PullRequest.URL, "/pull/7") || got.PullRequest.Base != "develop" {
		t.Errorf("pull_request = %+v", got.PullRequest)
	}
	if got.Checks == nil || got.Checks.Passed != 1 || got.Checks.Failed != 0 || got.Checks.Running != 0 || len(got.Checks.Items) != 1 ||
		got.Checks.Items[0].Name != "build" || got.Checks.Items[0].State != "passed" || len(got.Checks.Missing) != 0 {
		t.Errorf("checks = %+v", got.Checks)
	}
	if got.Review == nil || got.Review.Approvals != 1 || len(got.Review.ChangesRequestedBy) != 0 {
		t.Errorf("review = %+v", got.Review)
	}
	if got.Position == nil || got.Position.Ahead != 1 || got.Position.Behind != 0 || got.Tag != nil || len(got.Warnings) != 0 {
		t.Errorf("position = %+v, tag = %+v, warnings = %v", got.Position, got.Tag, got.Warnings)
	}
	if len(e.puts)+len(e.posts)+len(e.patches)+len(e.gqls) != 0 {
		t.Error("status only reads")
	}
}

// statusDoc runs status --json and decodes the document into a generic map, so
// the tests can tell a null from an absent key.
func statusDoc(t *testing.T, e *startEnv) map[string]any {
	t.Helper()
	if err := e.run(false, "", "status", "--json"); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout must be one JSON document: %v\n%s", err, e.out)
	}
	for _, key := range []string{"schema", "branch", "pull_request", "checks", "review", "position", "tag", "warnings"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("the key %q must never disappear: %s", key, e.out)
		}
	}
	return doc
}

func TestStatusJSONReportsADraftWithFailingChecksAndRequestedChanges(t *testing.T) {
	e, tip := finishEnv(t)
	e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
	e.serveGate(tip, `{"total_count":3,"check_runs":[{"name":"a","status":"completed","conclusion":"failure"},{"name":"b","status":"in_progress","conclusion":null},{"name":"c","status":"completed","conclusion":"success"}]}`,
		`{"total_count":0,"statuses":[]}`, `[{"user":{"login":"bob"},"state":"CHANGES_REQUESTED"}]`)
	doc := statusDoc(t, e)
	if doc["pull_request"].(map[string]any)["state"] != "draft" {
		t.Errorf("pull_request = %v", doc["pull_request"])
	}
	checks := doc["checks"].(map[string]any)
	if checks["passed"] != 1.0 || checks["failed"] != 1.0 || checks["running"] != 1.0 {
		t.Errorf("checks = %v", checks)
	}
	states := map[string]string{}
	for _, it := range checks["items"].([]any) {
		m := it.(map[string]any)
		states[m["name"].(string)] = m["state"].(string)
	}
	if states["a"] != "failure" || states["b"] != "running" || states["c"] != "passed" {
		t.Errorf("items = %v", states)
	}
	by := doc["review"].(map[string]any)["changes_requested_by"].([]any)
	if len(by) != 1 || by[0] != "bob" {
		t.Errorf("review = %v", doc["review"])
	}
}

func TestStatusJSONWithoutAPRHasNullPartsAndEmptyLists(t *testing.T) {
	e := newStartEnv(t)
	e.workBranch(t, featBranch, "develop")
	e.pages[e.prList(featBranch)] = "[]"
	e.pages[e.allPRs(featBranch)] = "[]"
	doc := statusDoc(t, e)
	for _, key := range []string{"pull_request", "checks", "review", "tag"} {
		if doc[key] != nil {
			t.Errorf("%s must be null: %v", key, doc[key])
		}
	}
	if w, ok := doc["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings must be an empty list: %v", doc["warnings"])
	}
	if doc["position"] == nil {
		t.Error("the position is local and is there without a PR")
	}
}

func TestStatusJSONSaysWhetherAMergedReleaseHasItsTag(t *testing.T) {
	e, branch := releaseFinish(t)
	e.pages[e.prList(branch)] = "[]"
	e.pages[e.allPRs(branch)] = "[" + mergedPR(branch, "release-type/minor") + "]"
	e.pages[changelogAt(mergeSHA)] = "HTTP 404"
	doc := statusDoc(t, e)
	tag := doc["tag"].(map[string]any)
	if tag["name"] != "billing/1.5.0" || tag["exists"] != false {
		t.Errorf("tag = %v", tag)
	}
	if w := doc["warnings"].([]any); len(w) != 1 || !strings.Contains(w[0].(string), "gh mate tag --pr 7") {
		t.Errorf("warnings = %v", doc["warnings"])
	}
	if doc["pull_request"].(map[string]any)["state"] != "merged" || doc["checks"] != nil {
		t.Errorf("a merged PR has no checks: %v", doc)
	}

	e, branch = releaseFinish(t)
	e.pages[e.prList(branch)] = "[]"
	e.pages[e.allPRs(branch)] = "[" + mergedPR(branch, "release-type/minor") + "]"
	e.pages[tagsBilling] = tagRefs("billing/1.4.0", oldSHA, "billing/1.5.0", mergeSHA)
	doc = statusDoc(t, e)
	if tag := doc["tag"].(map[string]any); tag["exists"] != true || len(doc["warnings"].([]any)) != 0 {
		t.Errorf("a tagged release: tag = %v, warnings = %v", doc["tag"], doc["warnings"])
	}
}

func TestStatusJSONPrintsNothingWhenAReadFails(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, "HTTP 500", "HTTP 500", "HTTP 500")
	if err := e.run(false, "", "status", "--json"); err == nil {
		t.Fatal("an unreadable gate must fail")
	}
	if e.out.Len() != 0 {
		t.Errorf("half a document is worse than none: %q", e.out)
	}
}

func TestStatusJSONNeverCarriesAControlCharacterFromOutside(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, "{\"total_count\":1,\"check_runs\":[{\"name\":\"a\\u001b[31mb\\u009bc\",\"status\":\"completed\",\"conclusion\":\"success\"}]}",
		`{"total_count":0,"statuses":[]}`, approval(tip))
	statusDoc(t, e)
	for _, r := range e.out.String() {
		if r == 0x1b || (r >= 0x80 && r < 0xa0) {
			t.Fatalf("a control character reached the terminal: %q", e.out)
		}
	}
	if !strings.Contains(e.out.String(), "a?[31mb?c") {
		t.Errorf("the check name must be cleaned, not dropped: %s", e.out)
	}
}

// --json adds a view; the text of status is the one it always had.
func TestStatusWithoutJSONStaysText(t *testing.T) {
	e, _ := finishEnv(t)
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(strings.TrimSpace(e.out.String()), "{") || !strings.HasPrefix(e.out.String(), "Branch "+featBranch) {
		t.Errorf("status without --json must stay text:\n%s", e.out)
	}
}
