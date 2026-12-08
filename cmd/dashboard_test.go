package cmd

import (
	"context"
	"net/url"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"gh-mate/internal/dashboard"
)

func openList(page string) string {
	q := url.Values{"state": {"open"}, "per_page": {"100"}, "page": {page}}
	return "repos/acme/gh-mate/pulls?" + q.Encode()
}

func by(author, pr string) string {
	return strings.Replace(pr, `"number":`, `"user":{"login":"`+author+`"},"number":`, 1)
}

// deps are the ones env.run uses, to be completed with a fake screen.
func (e *startEnv) deps(typed string) Deps {
	return Deps{Dir: e.dir, Origin: e.origin, Interactive: true, In: strings.NewReader(typed),
		Connect: func(string) (Conn, error) { return Conn{Login: e.active, REST: e, GraphQL: e}, nil }}
}

// visit is one opening of the screen: it reads, then presses the keys.
type visit []string

// dash runs gh mate dashboard, playing the visits on the screen, and returns
// what each one showed after its read. Opening it once more quits.
func dash(t *testing.T, e *startEnv, typed string, visits ...visit) ([]string, error) {
	t.Helper()
	var shown []string
	d := e.deps(typed)
	d.Screen = func(_ context.Context, m dashboard.Model) (dashboard.Model, error) {
		next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
		next, _ = next.Update(next.Init()())
		shown = append(shown, ansi.Strip(next.View().Content))
		if len(visits) > 0 {
			for _, k := range visits[0] {
				next, _ = next.Update(tea.KeyPressMsg{Code: []rune(k)[0], Text: k})
				shown[len(shown)-1] += ansi.Strip(next.View().Content)
			}
			visits = visits[1:]
		}
		return next.(dashboard.Model), nil
	}
	root := NewRoot(d)
	root.SetArgs([]string{"dashboard"})
	root.SetOut(e.out)
	root.SetErr(e.errOut)
	err := root.Execute()
	return shown, err
}

// dashEnv is finishEnv with the PR also in the list of open pull requests.
func dashEnv(t *testing.T) (*startEnv, string) {
	e, tip := finishEnv(t)
	e.pages[openList("1")] = "[" + by("alice", openPR(featBranch, "develop", tip, false)) + "]"
	e.pages[prPath] = openPR(featBranch, "develop", tip, false)
	return e, tip
}

func wantAll(t *testing.T, out string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(out, p) {
			t.Errorf("missing %q in:\n%s", p, out)
		}
	}
}

func writes(e *startEnv) int { return len(e.puts) + len(e.posts) + len(e.patches) + len(e.gqls) }

func TestDashboardNeedsATerminal(t *testing.T) {
	e, _ := dashEnv(t)
	err := e.run(false, "", "dashboard")
	if err == nil || !strings.Contains(err.Error(), "terminal") || !strings.Contains(err.Error(), "gh mate status") {
		t.Errorf("err = %v", err)
	}
}

func TestDashboardListsMyPRsAndTheLocalBranchesOfTheModel(t *testing.T) {
	e, tip := dashEnv(t)
	gitIn(t, e.dir, "branch", "chore/local-only")
	gitIn(t, e.dir, "branch", "bugfix/theirs")
	gitIn(t, e.dir, "branch", "scratch")
	e.pages[openList("1")] = "[" + strings.Join([]string{
		by("Alice", openPR(featBranch, "develop", tip, false)),
		by("bob", strings.Replace(openPR("bugfix/theirs", "develop", tip, true), `"number":7`, `"number":8`, 1)),
		by("alice", strings.Replace(openPR("feature/elsewhere", "develop", tip, true), `"number":7`, `"number":9`, 1)),
		by("bob", strings.Replace(openPR("feature/not-mine", "develop", tip, true), `"number":7`, `"number":10`, 1)),
	}, ",") + "]"
	e.pages["repos/acme/gh-mate/pulls/8/reviews?per_page=100"] = "[]"
	e.pages["repos/acme/gh-mate/pulls/9/reviews?per_page=100"] = "[]"
	shown, err := dash(t, e, "")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, shown[0], featBranch, "#7 ready", "1 passed, 0 failed, 0 running", "approved by 1", "chore/local-only", "no open PR",
		"bugfix/theirs", "#8 draft", "feature/elsewhere", "#9 draft")
	for _, no := range []string{"scratch", "feature/not-mine", "develop  ", "Error:"} {
		if strings.Contains(shown[0], no) {
			t.Errorf("%q must not be listed:\n%s", no, shown[0])
		}
	}
	if writes(e) != 0 {
		t.Error("opening the dashboard only reads")
	}
}

func TestDashboardShowsUnmetRequiredChecks(t *testing.T) {
	e, _ := dashEnv(t)
	e.require("develop", "lint", "[]")
	shown, err := dash(t, e, "")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, shown[0], "1 required not met", `required check "lint" is missing`)
}

func TestDashboardShowsFailedReadsAsErrors(t *testing.T) {
	e, tip := dashEnv(t)
	e.serveGate(tip, "HTTP 500", "HTTP 500", "HTTP 502")
	shown, err := dash(t, e, "")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, shown[0], "checks: error", "review: error", "Error:")

	e, _ = dashEnv(t)
	e.pages["repos/acme/gh-mate/branches/develop"] = "HTTP 500"
	shown, err = dash(t, e, "")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, shown[0], "required unknown", "Error:")

	e, _ = dashEnv(t)
	e.pages[openList("1")] = "HTTP 500"
	shown, err = dash(t, e, "")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, shown[0], featBranch, "PR unknown", "Error:")
	if strings.Contains(shown[0], "no open PR") {
		t.Errorf("an unread list is not an empty one:\n%s", shown[0])
	}
}

func TestDashboardFinishRunsTheFinishCommandWithItsGuards(t *testing.T) {
	e, tip := dashEnv(t)
	e.serveGate(tip, greenRuns, `{"total_count":0,"statuses":[]}`, "[]")
	shown, err := dash(t, e, "\n", visit{"f", "y"})
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, e.out.String(), "PR #7 is not ready to finish", "no approving review", "Press Enter")
	wantAll(t, e.errOut.String(), "nothing was merged")
	if writes(e) != 0 || len(shown) != 2 {
		t.Errorf("writes = %d, screens = %d: the screen comes back and nothing is written", writes(e), len(shown))
	}

	e, _ = dashEnv(t)
	if _, err := dash(t, e, "\n", visit{"f", "y"}); err != nil {
		t.Fatal(err)
	}
	wantAll(t, e.out.String(), "PR #7 merged into develop", "Clone is on develop")

	e, _ = dashEnv(t)
	if _, err := dash(t, e, "", visit{"f", "n"}); err != nil {
		t.Fatal(err)
	}
	if writes(e) != 0 {
		t.Error("an unconfirmed finish writes nothing")
	}
}

func TestDashboardAbortStillAsksTheCommandsOwnQuestion(t *testing.T) {
	e, _ := dashEnv(t)
	if _, err := dash(t, e, "n\n\n", visit{"a", "y"}); err != nil {
		t.Fatal(err)
	}
	wantAll(t, e.out.String(), "PR #7 will be closed", "[y/N]", "Press Enter")
	wantAll(t, e.errOut.String(), "not confirmed")
	if writes(e) != 0 || !e.remoteHas(t, featBranch) {
		t.Error("a refused abort changes nothing")
	}
}

func TestDashboardReadyAndUpdateRunTheirCommands(t *testing.T) {
	e, tip := dashEnv(t)
	e.pages[openList("1")] = "[" + by("alice", openPR(featBranch, "develop", tip, true)) + "]"
	e.pages[prPath] = openPR(featBranch, "develop", tip, true)
	if _, err := dash(t, e, "\n\n", visit{"r"}, visit{"u"}); err != nil {
		t.Fatal(err)
	}
	if len(e.gqls) != 1 {
		t.Errorf("gqls = %v", e.gqls)
	}
	wantAll(t, e.out.String(), "PR #7 is ready for review", "already up to date with origin/develop")
}

func TestDashboardDoesNotActOnABranchThatStoppedBeingCheckedOut(t *testing.T) {
	e, _ := dashEnv(t)
	d := e.deps("\n")
	opened := 0
	d.Screen = func(_ context.Context, m dashboard.Model) (dashboard.Model, error) {
		if opened++; opened > 1 {
			return m, nil
		}
		next, _ := m.Update(m.Init()())
		next, _ = next.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})
		gitIn(t, e.dir, "switch", "-q", "develop") // in another terminal
		return next.(dashboard.Model), nil
	}
	root := NewRoot(d)
	root.SetArgs([]string{"dashboard"})
	root.SetOut(e.out)
	root.SetErr(e.errOut)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	wantAll(t, e.errOut.String(), "no longer checked out")
}
