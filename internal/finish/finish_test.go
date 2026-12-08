package finish

import (
	"strings"
	"testing"
)

func ok(name string) Check { return Check{Name: name, Done: true, Conclusion: "success"} }

const head = "1111111111111111111111111111111111111111"

func approved(u string) Review {
	return Review{User: u, State: "APPROVED", Commit: head, Association: "COLLABORATOR"}
}

var green = []Check{{Name: "build", Done: true, Conclusion: "success"}}

func TestGateLetsAReadyApprovedGreenPRThrough(t *testing.T) {
	got := Gate(Input{Head: head, Checks: []Check{ok("build"), {Name: "lint", Done: true, Conclusion: "skipped"}, {Name: "x", Done: true, Conclusion: "neutral"}}, Reviews: []Review{approved("ann")}})
	if len(got) != 0 {
		t.Errorf("nothing is missing, got %v", got)
	}
}

func TestGateListsEverythingThatIsMissing(t *testing.T) {
	got := strings.Join(Gate(Input{Head: head,
		Draft:   true,
		Checks:  []Check{{Name: "build", Done: false}, {Name: "test", Done: true, Conclusion: "failure"}},
		Reviews: nil,
	}), "\n")
	for _, want := range []string{"draft", `"build"`, "not finished", `"test"`, "failure", "approving review"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestGateTreatsAnyUnknownConclusionAsAFailure(t *testing.T) {
	for _, c := range []string{"failure", "cancelled", "timed_out", "action_required", "stale", "startup_failure", "", "weird"} {
		if got := Gate(Input{Head: head, Checks: []Check{{Name: "b", Done: true, Conclusion: c}}, Reviews: []Review{approved("a")}}); len(got) != 1 {
			t.Errorf("conclusion %q must block, got %v", c, got)
		}
	}
}

func TestGateUsesTheLatestReviewOfEachPerson(t *testing.T) {
	changes := Review{User: "bob", State: "CHANGES_REQUESTED"}
	if got := Gate(Input{Head: head, Checks: green, Reviews: []Review{approved("ann"), changes}}); len(got) != 1 || !strings.Contains(got[0], "changes") {
		t.Errorf("changes requested must block: %v", got)
	}
	if got := Gate(Input{Head: head, Checks: green, Reviews: []Review{changes, approved("bob")}}); len(got) != 0 {
		t.Errorf("a later approval replaces the request: %v", got)
	}
	if got := Gate(Input{Head: head, Checks: green, Reviews: []Review{approved("bob"), {User: "bob", State: "COMMENTED"}}}); len(got) != 0 {
		t.Errorf("a comment does not take back an approval: %v", got)
	}
	if got := Gate(Input{Head: head, Checks: green, Reviews: []Review{approved("bob"), {User: "bob", State: "DISMISSED"}}}); len(got) != 1 {
		t.Errorf("a dismissed approval is not an approval: %v", got)
	}
}

func TestGateUnreviewedSkipsOnlyTheMissingApproval(t *testing.T) {
	if got := Gate(Input{Head: head, Checks: green, Unreviewed: true}); len(got) != 0 {
		t.Errorf("--unreviewed allows no approval: %v", got)
	}
	if got := Gate(Input{Head: head, Checks: green, Unreviewed: true, Reviews: []Review{{User: "bob", State: "CHANGES_REQUESTED"}}}); len(got) != 1 {
		t.Errorf("--unreviewed never overrides a requested change: %v", got)
	}
	if got := Gate(Input{Head: head, Checks: green, Unreviewed: true, Draft: true}); len(got) != 1 {
		t.Errorf("--unreviewed never overrides a draft: %v", got)
	}
}

func TestGateNamesCannotCarryControlCharacters(t *testing.T) {
	got := strings.Join(Gate(Input{Head: head, Checks: []Check{{Name: "a\x1b[2Jb", Done: true, Conclusion: "failure"}}, Reviews: []Review{approved("x")}}), "")
	if strings.ContainsRune(got, 0x1b) {
		t.Errorf("escape sequence reached the message: %q", got)
	}
}

// No check at all is not a pass: CI may simply not have registered them yet.
func TestGateStopsWhenThereIsNoCheckAtAll(t *testing.T) {
	got := Gate(Input{Head: head, Reviews: []Review{approved("a")}})
	if len(got) != 1 || !strings.Contains(got[0], "--no-checks") {
		t.Errorf("got %v", got)
	}
	if got := Gate(Input{Head: head, NoChecks: true, Reviews: []Review{approved("a")}}); len(got) != 0 {
		t.Errorf("--no-checks allows a commit with none: %v", got)
	}
}

func TestGateNoChecksNeverOverridesACheckThatExists(t *testing.T) {
	for _, c := range []Check{{Name: "b", Done: false}, {Name: "b", Done: true, Conclusion: "failure"}} {
		if got := Gate(Input{Head: head, NoChecks: true, Checks: []Check{c}, Reviews: []Review{approved("a")}}); len(got) != 1 {
			t.Errorf("%+v must still block: %v", c, got)
		}
	}
}

// An approval vouches for the code that was read, by someone who answers for
// the repository. Anything else is not an approval.
func TestGateCountsOnlyApprovalsOfTheHeadByPeopleOfTheRepository(t *testing.T) {
	with := func(commit, association string) []Review {
		return []Review{{User: "eve", State: "APPROVED", Commit: commit, Association: association}}
	}
	for _, a := range []string{"OWNER", "MEMBER", "COLLABORATOR"} {
		if got := Gate(Input{Head: head, Checks: green, Reviews: with(head, a)}); len(got) != 0 {
			t.Errorf("%s may approve: %v", a, got)
		}
	}
	for _, a := range []string{"CONTRIBUTOR", "FIRST_TIME_CONTRIBUTOR", "FIRST_TIMER", "MANNEQUIN", "NONE", ""} {
		if got := Gate(Input{Head: head, Checks: green, Reviews: with(head, a)}); len(got) != 1 {
			t.Errorf("an approval by %q must not count: %v", a, got)
		}
	}
	for _, commit := range []string{"2222222222222222222222222222222222222222", ""} {
		if got := Gate(Input{Head: head, Checks: green, Reviews: with(commit, "OWNER")}); len(got) != 1 {
			t.Errorf("an approval of %q must not count: %v", commit, got)
		}
	}
	if got := Gate(Input{Checks: green, Reviews: with("", "OWNER")}); len(got) != 1 {
		t.Errorf("without a head nothing is approved: %v", got)
	}
}

func TestGateKeepsAChangeRequestOfAnyoneAndAnyCommit(t *testing.T) {
	old := Review{User: "eve", State: "CHANGES_REQUESTED", Commit: "2222222222222222222222222222222222222222", Association: "NONE"}
	got := Gate(Input{Head: head, Checks: green, Reviews: []Review{approved("ann"), old}})
	if len(got) != 1 || !strings.Contains(got[0], "changes") {
		t.Errorf("a requested change still blocks: %v", got)
	}
}

func TestReviewedFollowsTheOrderOfEachPersonsReviews(t *testing.T) {
	const old = "2222222222222222222222222222222222222222"
	r := func(user, state, commit, association string) Review {
		return Review{User: user, State: state, Commit: commit, Association: association}
	}
	for _, tt := range []struct {
		name               string
		reviews            []Review
		approvals, changes int
	}{
		{"an old approval clears one's own request but approves nothing", []Review{r("ann", "CHANGES_REQUESTED", old, "MEMBER"), r("ann", "APPROVED", old, "MEMBER")}, 0, 0},
		{"an outsider's approval clears only their own request", []Review{r("eve", "CHANGES_REQUESTED", old, "NONE"), r("eve", "APPROVED", head, "NONE")}, 0, 0},
		{"an outsider's request stands next to an owner's approval", []Review{r("ann", "APPROVED", head, "OWNER"), r("eve", "CHANGES_REQUESTED", head, "NONE")}, 1, 1},
		{"a dismissal takes the approval back", []Review{r("ann", "APPROVED", head, "OWNER"), r("ann", "DISMISSED", head, "OWNER")}, 0, 0},
		{"a pending review changes nothing", []Review{r("ann", "APPROVED", head, "OWNER"), r("ann", "PENDING", head, "OWNER")}, 1, 0},
		{"a later approval of the head counts", []Review{r("ann", "APPROVED", old, "OWNER"), r("ann", "APPROVED", head, "OWNER")}, 1, 0},
		{"the latest approval is the one that counts", []Review{r("ann", "APPROVED", head, "OWNER"), r("ann", "APPROVED", old, "OWNER")}, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			approvals, changes := Reviewed(tt.reviews, head)
			if approvals != tt.approvals || len(changes) != tt.changes {
				t.Errorf("approvals=%d changes=%v, want %d and %d", approvals, changes, tt.approvals, tt.changes)
			}
		})
	}
}

func TestGateRefusesAMissingOrUnpassedRequiredCheckAndNamesEachOnce(t *testing.T) {
	got := Gate(Input{Head: head, Reviews: []Review{approved("ann")},
		Checks:   []Check{ok("build"), {Name: "test", Done: true, Conclusion: "failure"}, {Name: "slow"}},
		Required: []Required{{Name: "build"}, {Name: "test"}, {Name: "slow"}, {Name: "deploy"}},
	})
	want := []string{
		`required check "test" did not pass ("failure")`,
		`required check "slow" is not finished`,
		`required check "deploy" is missing on the head commit`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
}

func TestNoChecksNeverSkipsARequiredCheck(t *testing.T) {
	got := Gate(Input{Head: head, Reviews: []Review{approved("ann")}, NoChecks: true, Required: []Required{{Name: "build"}}})
	if len(got) != 1 || !strings.Contains(got[0], `"build"`) {
		t.Errorf("got %v", got)
	}
}

func TestARequiredCheckBoundToAnAppNeedsThatApp(t *testing.T) {
	need := []Required{{Name: "build", App: 5}}
	for name, c := range map[string]struct {
		check Check
		want  string
	}{
		"its app":       {Check{Name: "build", App: 5, Done: true, Conclusion: "success"}, ""},
		"another app":   {Check{Name: "build", App: 6, Done: true, Conclusion: "success"}, "from app 5) is missing"},
		"commit status": {Check{Name: "build", Status: true, Done: true, Conclusion: "success"}, "was not posted by that app"},
	} {
		got := strings.Join(Unmet(need, []Check{c.check}), "\n")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestRequiredNamesCannotCarryControlCharacters(t *testing.T) {
	got := Unmet([]Required{{Name: "a\x1b[2Jb"}}, nil)
	if len(got) != 1 || strings.ContainsRune(got[0], 0x1b) {
		t.Errorf("got %q", got)
	}
}
