package cmd

import (
	"fmt"
	"strings"
	"testing"
)

// autoPull is a merged PR of releaseWithHistory with its labels.
func autoPull(n int, head string, labels ...string) string {
	var ls []string
	for _, l := range labels {
		ls = append(ls, fmt.Sprintf("{\"name\":%q}", l))
	}
	return fmt.Sprintf(`{"number":%d,"title":"t","state":"closed","merged_at":"2026-12-01T00:00:00Z","labels":[%s],"head":{"ref":%q},"base":{"ref":"develop"}}`, n, strings.Join(ls, ","), head)
}

func autoPulls(e *startEnv, sha string, prs ...string) {
	e.pages["repos/acme/gh-mate/commits/"+sha+"/pulls?per_page=100"] = "[" + strings.Join(prs, ",") + "]"
}

// autoRelease serves the creation of release/billing-<version>.
func autoRelease(e *startEnv, version, _ string) {
	branch := "release/billing-" + version
	e.pages[e.prList(branch)] = "[]"
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(8, branch, "main")
	e.postPages["repos/acme/gh-mate/issues/8/labels"] = `[]`
}

func TestStartReleaseAutoMakesTheSameReleaseAsTheIncrementItDecided(t *testing.T) {
	e, _ := releaseWithHistory(t)
	if err := e.run(false, "", "start", "release", "billing", "auto"); err != nil {
		t.Fatal(err)
	}
	// #12 is a feature (minor), #14 a chore (nothing); #15 and #16 are not changes
	if !e.remoteHas(t, "release/billing-1.1.0") {
		t.Fatal("a feature since the tag makes a minor release")
	}
	out := e.out.String()
	if !strings.Contains(out, "auto: minor (2 PRs since billing/1.0.0: 0 major, 1 minor, 0 patch, 1 none)") {
		t.Errorf("it must say what it decided and why:\n%s", out)
	}
	if e.posts[1] != `repos/acme/gh-mate/issues/8/labels {"labels":["release-type/minor"]}` || !strings.Contains(e.posts[0], `"base":"main"`) {
		t.Errorf("posts = %v", e.posts)
	}
}

func TestStartReleaseAutoTakesTheHighestLabelAndIgnoresWhatIsNotOne(t *testing.T) {
	e, shas := releaseWithHistory(t)
	autoPulls(e, shas[0], autoPull(12, "feature/proj-31-login", "bump/major", "bug"))
	autoRelease(e, "2.0.0", "major")
	if err := e.run(false, "", "start", "release", "billing", "auto"); err != nil {
		t.Fatal(err)
	}
	if !e.remoteHas(t, "release/billing-2.0.0") || !strings.Contains(e.out.String(), "auto: major (2 PRs since billing/1.0.0: 1 major, 0 minor, 0 patch, 1 none)") {
		t.Errorf("out = %s, posts = %v", e.out, e.posts)
	}

	e, shas = releaseWithHistory(t)
	autoPulls(e, shas[0], autoPull(12, "feature/proj-31-login", "bump/MAJOR", "bump/huge", "bump/major\n"))
	if err := e.run(false, "", "start", "release", "billing", "auto"); err != nil || !e.remoteHas(t, "release/billing-1.1.0") {
		t.Errorf("labels that are not one of the four exact spellings are no decision: %v\n%s", err, e.out)
	}
}

func TestStartReleaseAutoCreatesNothingWhenNothingMovesTheVersion(t *testing.T) {
	for name, setup := range map[string]func(*startEnv, []string){
		"every PR decided none": func(e *startEnv, shas []string) {
			autoPulls(e, shas[0], autoPull(12, "feature/proj-31-login", "bump/none"))
		},
		"no PR at all": func(e *startEnv, shas []string) {
			autoPulls(e, shas[0])
			autoPulls(e, shas[1])
		},
	} {
		e, shas := releaseWithHistory(t)
		setup(e, shas)
		err := e.run(false, "", "start", "release", "billing", "auto")
		if err == nil || !strings.Contains(err.Error(), "nothing to release") || !strings.Contains(err.Error(), "billing/1.0.0") ||
			!strings.Contains(err.Error(), "minor") {
			t.Errorf("%s: the error must say why and that an increment can be typed: %v", name, err)
		}
		if len(e.posts) != 0 || e.remoteHas(t, "release/billing-1.1.0") || gitIn(t, e.dir, "branch", "--show-current") != "develop" {
			t.Errorf("%s: nothing may be created: posts %v", name, e.posts)
		}
	}
}

func TestStartReleaseAutoReadsOriginsDevelopNotALocalOneThatIsBehind(t *testing.T) {
	e, _ := releaseWithHistory(t)
	gitIn(t, e.dir, "reset", "-q", "--hard", "HEAD~3") // the local develop is back at the tag
	if err := e.run(false, "", "start", "release", "billing", "auto"); err != nil {
		t.Fatalf("the PRs are on origin: %v", err)
	}
	if !e.remoteHas(t, "release/billing-1.1.0") {
		t.Error("the release must be decided from origin's develop")
	}
}

func TestStartReleaseAutoDryRunSaysTheVersionAndWritesNothing(t *testing.T) {
	e, _ := releaseWithHistory(t)
	out, err := dryRun(t, e, "start", "release", "billing", "auto")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "auto: minor (2 PRs since billing/1.0.0", "release/billing-1.1.0")
	if len(e.posts) != 0 || e.remoteHas(t, "release/billing-1.1.0") {
		t.Errorf("a dry run writes nothing: %v", e.posts)
	}
}

func TestStartReleaseWithATypedIncrementStaysAsItWas(t *testing.T) {
	e, _ := releaseWithHistory(t)
	autoRelease(e, "1.0.1", "patch")
	if err := e.run(false, "", "start", "release", "billing", "patch"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.out.String(), "auto:") || !e.remoteHas(t, "release/billing-1.0.1") {
		t.Errorf("a typed increment is not decided by anybody else:\n%s", e.out)
	}
}

// The user can cancel a release and make it again, so a wrong decision costs
// one command: abort closes the PR and deletes the branch.
func TestAReleaseStartedByAutoCanBeAbortedAndMadeAgainWithAnotherIncrement(t *testing.T) {
	e, _ := releaseWithHistory(t)
	if err := e.run(false, "", "start", "release", "billing", "auto"); err != nil {
		t.Fatal(err)
	}
	branch := "release/billing-1.1.0"
	if !e.remoteHas(t, branch) || gitIn(t, e.dir, "branch", "--show-current") != branch {
		t.Fatal("the release must be started and checked out")
	}
	open := strings.Replace(openPR(branch, "main", gitIn(t, e.dir, "rev-parse", "HEAD"), true), `"number":7`, `"number":8`, 1)
	e.pages[e.prList(branch)] = "[" + open + "]"
	e.patchPages = map[string]string{"repos/acme/gh-mate/pulls/8": `{"state":"closed"}`}
	if err := e.run(false, "", "abort", "--yes"); err != nil {
		t.Fatalf("abort must accept a release branch: %v", err)
	}
	if e.remoteHas(t, branch) || gitIn(t, e.dir, "branch", "--list", branch) != "" {
		t.Error("abort must delete the release branch, here and on origin")
	}
	e.pages[e.prList(branch)] = "[]"
	e.pages[e.prList("release/billing-2.0.0")] = "[]"
	e.postPages["repos/acme/gh-mate/pulls"] = prJSON(9, "release/billing-2.0.0", "main")
	e.postPages["repos/acme/gh-mate/issues/9/labels"] = `[]`
	if err := e.run(false, "", "start", "release", "billing", "major"); err != nil || !e.remoteHas(t, "release/billing-2.0.0") {
		t.Errorf("it can be made again with the increment that was meant: %v", err)
	}
}
