package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const ciPR = "repos/acme/gh-mate/pulls/7"

// ciRun runs gh mate the way a GitHub Actions job does: no clone, no gh login,
// only the runner's environment. It reports the connections that were opened.
func ciRun(t *testing.T, e *env, vars map[string]string, args ...string) (connected []string, err error) {
	t.Helper()
	root := NewRoot(Deps{
		Dir:    t.TempDir(), // not even a git repository
		Getenv: func(k string) string { return vars[k] },
		Connect: func(string) (Conn, error) {
			return Conn{}, errors.New("there is no gh login on a runner")
		},
		ConnectToken: func(host, token string) (Conn, error) {
			connected = append(connected, host+" "+token)
			return Conn{REST: e, GraphQL: e}, nil
		},
	})
	root.AddCommand(&cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		e.ran = true
		return nil
	}})
	e.out, e.errOut = &bytes.Buffer{}, &bytes.Buffer{}
	root.SetOut(e.out)
	root.SetErr(e.errOut)
	root.SetArgs(args)
	return connected, root.Execute()
}

func runnerEnv() map[string]string {
	return map[string]string{
		"GITHUB_ACTIONS":    "true",
		"GITHUB_SERVER_URL": "https://github.com",
		"GITHUB_REPOSITORY": "acme/gh-mate",
		"GH_TOKEN":          "job-token",
	}
}

func ciPages(head, base string) *env {
	return &env{pages: map[string]string{
		ciPR:       openPR(head, base, strings.Repeat("a", 40), false),
		cfgDevelop: "HTTP 404",
		cfgMain:    "HTTP 404",
	}}
}

func TestCheckInCINeedsNoRegisteredCloneAndUsesTheJobToken(t *testing.T) {
	e := ciPages("feature/proj-31-login", "develop")
	connected, err := ciRun(t, e, runnerEnv(), "check", "--pr", "7")
	if err != nil {
		t.Fatal(err)
	}
	if len(connected) != 1 || connected[0] != "github.com job-token" {
		t.Errorf("connected = %q", connected)
	}
	if !strings.Contains(e.out.String(), "follows the Gitflow model") {
		t.Errorf("out = %q", e.out)
	}
	if !strings.Contains(e.errOut.String(), "acme/gh-mate") || strings.Contains(e.errOut.String()+e.out.String(), "job-token") {
		t.Errorf("the banner names the repository and never the token: %q", e.errOut)
	}
}

func TestCheckInCIFailsAPullRequestThatBreaksTheModel(t *testing.T) {
	e := ciPages("feature/proj-31-login", "main")
	if _, err := ciRun(t, e, runnerEnv(), "check", "--pr", "7"); err == nil || !strings.Contains(e.out.String(), "[target]") {
		t.Errorf("err = %v, out = %q", err, e.out)
	}
}

func TestCheckInCIUsesTheRunnersHostAndFallsBackToGitHubToken(t *testing.T) {
	vars := runnerEnv()
	vars["GITHUB_SERVER_URL"] = "https://GitHub.Example.test"
	vars["GH_TOKEN"], vars["GITHUB_TOKEN"] = "", "other-token"
	connected, err := ciRun(t, ciPages("feature/proj-31-login", "develop"), vars, "check", "--pr", "7")
	if err != nil {
		t.Fatal(err)
	}
	if len(connected) != 1 || connected[0] != "github.example.test other-token" {
		t.Errorf("connected = %q", connected)
	}
}

func TestCheckInCIFailsClosedOnAnIncompleteOrOddEnvironment(t *testing.T) {
	cases := map[string][2]string{
		"no token":           {"GH_TOKEN", ""},
		"no repository":      {"GITHUB_REPOSITORY", ""},
		"bad repository":     {"GITHUB_REPOSITORY", "acme/gh-mate/../x"},
		"no server":          {"GITHUB_SERVER_URL", ""},
		"plain http":         {"GITHUB_SERVER_URL", "http://github.com"},
		"user in the server": {"GITHUB_SERVER_URL", "https://github.com@evil.test"},
		"port in the server": {"GITHUB_SERVER_URL", "https://github.com:8443"},
		"path in the server": {"GITHUB_SERVER_URL", "https://github.com/x"},
		"query in server":    {"GITHUB_SERVER_URL", "https://github.com?x=1"},
		"bad host":           {"GITHUB_SERVER_URL", "https://-evil.test"},
	}
	for name, c := range cases {
		vars := runnerEnv()
		vars[c[0]] = c[1]
		e := ciPages("feature/proj-31-login", "develop")
		connected, err := ciRun(t, e, vars, "check", "--pr", "7")
		if err == nil || len(connected) != 0 || len(e.calls) != 0 {
			t.Errorf("%s: err = %v, connected = %q, calls = %q", name, err, connected, e.calls)
		}
	}
}

func TestCheckInCIRequiresThePullRequestNumber(t *testing.T) {
	e := ciPages("feature/proj-31-login", "develop")
	if _, err := ciRun(t, e, runnerEnv(), "check"); err == nil || !strings.Contains(err.Error(), "--pr") {
		t.Errorf("err = %v", err)
	}
}

func TestOnlyCheckSkipsTheRegistrationInCI(t *testing.T) {
	for _, args := range [][]string{{"probe"}, {"status"}, {"ready"}, {"tag"}, {"finish"}, {"start", "chore", "x"}} {
		e := ciPages("feature/proj-31-login", "develop")
		connected, err := ciRun(t, e, runnerEnv(), args...)
		if err == nil || len(connected) != 0 || e.ran {
			t.Errorf("%v: err = %v, connected = %q, ran = %v", args, err, connected, e.ran)
		}
	}
}

func TestCheckOutsideActionsStillRequiresTheRegistration(t *testing.T) {
	for _, v := range []string{"", "false", "1"} {
		vars := runnerEnv()
		vars["GITHUB_ACTIONS"] = v
		connected, err := ciRun(t, ciPages("feature/proj-31-login", "develop"), vars, "check", "--pr", "7")
		if err == nil || len(connected) != 0 {
			t.Errorf("GITHUB_ACTIONS=%q: err = %v, connected = %q", v, err, connected)
		}
	}
}

func TestCheckInCIWithAnEmptyPullRequestNumberNeverReadsAnything(t *testing.T) {
	e := ciPages("feature/proj-31-login", "develop")
	if _, err := ciRun(t, e, runnerEnv(), "check", "--pr", ""); err == nil || len(e.calls) != 0 {
		t.Errorf("err = %v, calls = %q", err, e.calls)
	}
}

func TestCheckJSONInCIFailsAPullRequestThatBreaksTheModelAndSaysWhich(t *testing.T) {
	e := ciPages("feature/proj-31-login", "main")
	_, err := ciRun(t, e, runnerEnv(), "check", "--pr", "7", "--json")
	if err == nil {
		t.Fatal("the gate must still fail")
	}
	var doc struct {
		OK         bool `json:"ok"`
		Violations []struct{ Rule, Message string }
	}
	if jerr := json.Unmarshal(e.out.Bytes(), &doc); jerr != nil {
		t.Fatalf("stdout must be one JSON document: %v\n%s", jerr, e.out)
	}
	if doc.OK || len(doc.Violations) == 0 || doc.Violations[0].Rule != "target" {
		t.Errorf("doc = %+v", doc)
	}
}

func TestCheckJSONNeverCarriesAControlCharacterFromOutside(t *testing.T) {
	// The API answers with the characters as JSON escapes: C1 CSI and ESC.
	e := ciPages("feature/aHOSTILEb", "develop")
	e.pages[ciPR] = strings.ReplaceAll(e.pages[ciPR], "HOSTILE", `\u009b\u001b[31m`)
	_, err := ciRun(t, e, runnerEnv(), "check", "--pr", "7", "--json")
	if err == nil {
		t.Fatal("a branch name like that does not follow the model")
	}
	if e.out.Len() == 0 {
		t.Fatalf("no document; err = %v", err)
	}
	for _, r := range e.out.String() {
		if r == 0x1b || (r >= 0x80 && r < 0xa0) {
			t.Fatalf("a control character reached the terminal: %q", e.out)
		}
	}
	if !strings.Contains(e.out.String(), "feature/a??[31mb") {
		t.Errorf("the branch must be cleaned, not dropped: %s", e.out)
	}
}
