package cmd

import (
	"strings"
	"testing"
)

// Apps such as CLA bots report a required check as a commit status.
func TestFinishAttributesAStatusToTheAppThatPostedIt(t *testing.T) {
	for _, tc := range []struct {
		name, creator, app string
		merges             bool
	}{
		{"the required app", `{"login":"cla[bot]","type":"Bot"}`, `{"id":5}`, true},
		{"another app", `{"login":"cla[bot]","type":"Bot"}`, `{"id":6}`, false},
		{"a person", `{"login":"mallory","type":"User"}`, "", false},
		{"unreadable app", `{"login":"cla[bot]","type":"Bot"}`, "HTTP 500", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tip := finishEnv(t)
			e.serveGate(tip, `{"total_count":0,"check_runs":[]}`, `{"total_count":1,"statuses":[{"context":"cla","state":"success"}]}`, approval(tip))
			e.require("develop", "", `[{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"cla","integration_id":5}]}}]`)
			e.pages["repos/acme/gh-mate/commits/"+tip+"/statuses?per_page=100"] = `[{"context":"cla","state":"success","creator":` + tc.creator + `}]`
			if tc.app != "" {
				e.pages["apps/cla"] = tc.app
			}
			err := e.run(false, "", "finish")
			if merged := len(e.puts) == 1; merged != tc.merges {
				t.Errorf("merged=%v err=%v\n%s", merged, err, e.out)
			}
			if !tc.merges && !strings.Contains(e.out.String()+errText(err), "cla") {
				t.Errorf("it must say why: %v\n%s", err, e.out)
			}
		})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
