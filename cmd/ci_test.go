package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const ciPR = "repos/acme/gh-flow/pulls/7"

// ciRun runs gh flow the way a GitHub Actions job does: no clone, no gh login,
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
		"GITHUB_REPOSITORY": "acme/gh-flow",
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
	if !strings.Contains(e.errOut.String(), "acme/gh-flow") || strings.Contains(e.errOut.String()+e.out.String(), "job-token") {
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
		"bad repository":     {"GITHUB_REPOSITORY", "acme/gh-flow/../x"},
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
