package cmd

import (
	"strings"
	"testing"

	"gh-mate/internal/ghapi"
)

func TestOnlyAReleaseOrHotfixMergedByOthersIsToldToBeTagged(t *testing.T) {
	for head, tag := range map[string]bool{"release/billing-1.0.0": true, "hotfix/crash": true, "feature/login": false} {
		e := newStartEnv(t)
		sha := strings.Repeat("a", 40)
		e.pages[prPath] = strings.Replace(openPR(head, "main", sha, false), `"state":"open"`, `"state":"closed","merged":true`, 1)
		client, err := ghapi.New(e, "acme/gh-mate")
		if err != nil {
			t.Fatal(err)
		}
		_, err = reread(client, ghapi.PullRequest{Number: 7, Head: head, HeadSHA: sha})
		if err == nil || strings.Contains(err.Error(), "gh mate tag --pr 7") != tag {
			t.Errorf("%s: %v", head, err)
		}
	}
}

func TestStatusListsEachCheck(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, `{"total_count":3,"check_runs":[{"name":"build","status":"completed","conclusion":"success"},`+
		`{"name":"lint\u001b[31m","status":"completed","conclusion":"failure"},{"name":"e2e","status":"queued"}]}`,
		`{"total_count":0,"statuses":[]}`, approval(tip))
	if err := e.run(false, "", "status"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	for _, want := range []string{"\n  build: passed\n", "\n  lint?[31m: failure\n", "\n  e2e: running\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// One unreadable read does not hide the rest of the report.
func TestStatusShowsTheReviewWhenThePosterOfAStatusCannotBeRead(t *testing.T) {
	e, tip := finishEnv(t)
	e.serveGate(tip, noRuns, `{"total_count":1,"statuses":[{"context":"cla","state":"success"}]}`, approval(tip))
	e.require("develop", "", `[{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"cla","integration_id":5}]}}]`)
	e.pages["repos/acme/gh-mate/commits/"+tip+"/statuses?per_page=100"] = "HTTP 500"
	err := e.run(false, "", "status")
	if err == nil || !strings.Contains(e.out.String(), "Review:") {
		t.Errorf("err=%v\n%s", err, e.out)
	}
}
