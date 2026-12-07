package finish

import (
	"strings"
	"testing"
)

func ok(name string) Check     { return Check{Name: name, Done: true, Conclusion: "success"} }
func approved(u string) Review { return Review{User: u, State: "APPROVED"} }

var green = []Check{{Name: "build", Done: true, Conclusion: "success"}}

func TestGateLetsAReadyApprovedGreenPRThrough(t *testing.T) {
	got := Gate(Input{Checks: []Check{ok("build"), {Name: "lint", Done: true, Conclusion: "skipped"}, {Name: "x", Done: true, Conclusion: "neutral"}}, Reviews: []Review{approved("ann")}})
	if len(got) != 0 {
		t.Errorf("nothing is missing, got %v", got)
	}
}

func TestGateListsEverythingThatIsMissing(t *testing.T) {
	got := strings.Join(Gate(Input{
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
		if got := Gate(Input{Checks: []Check{{Name: "b", Done: true, Conclusion: c}}, Reviews: []Review{approved("a")}}); len(got) != 1 {
			t.Errorf("conclusion %q must block, got %v", c, got)
		}
	}
}

func TestGateUsesTheLatestReviewOfEachPerson(t *testing.T) {
	changes := Review{User: "bob", State: "CHANGES_REQUESTED"}
	if got := Gate(Input{Checks: green, Reviews: []Review{approved("ann"), changes}}); len(got) != 1 || !strings.Contains(got[0], "changes") {
		t.Errorf("changes requested must block: %v", got)
	}
	if got := Gate(Input{Checks: green, Reviews: []Review{changes, approved("bob")}}); len(got) != 0 {
		t.Errorf("a later approval replaces the request: %v", got)
	}
	if got := Gate(Input{Checks: green, Reviews: []Review{approved("bob"), {User: "bob", State: "COMMENTED"}}}); len(got) != 0 {
		t.Errorf("a comment does not take back an approval: %v", got)
	}
	if got := Gate(Input{Checks: green, Reviews: []Review{approved("bob"), {User: "bob", State: "DISMISSED"}}}); len(got) != 1 {
		t.Errorf("a dismissed approval is not an approval: %v", got)
	}
}

func TestGateUnreviewedSkipsOnlyTheMissingApproval(t *testing.T) {
	if got := Gate(Input{Checks: green, Unreviewed: true}); len(got) != 0 {
		t.Errorf("--unreviewed allows no approval: %v", got)
	}
	if got := Gate(Input{Checks: green, Unreviewed: true, Reviews: []Review{{User: "bob", State: "CHANGES_REQUESTED"}}}); len(got) != 1 {
		t.Errorf("--unreviewed never overrides a requested change: %v", got)
	}
	if got := Gate(Input{Checks: green, Unreviewed: true, Draft: true}); len(got) != 1 {
		t.Errorf("--unreviewed never overrides a draft: %v", got)
	}
}

func TestGateNamesCannotCarryControlCharacters(t *testing.T) {
	got := strings.Join(Gate(Input{Checks: []Check{{Name: "a\x1b[2Jb", Done: true, Conclusion: "failure"}}, Reviews: []Review{approved("x")}}), "")
	if strings.ContainsRune(got, 0x1b) {
		t.Errorf("escape sequence reached the message: %q", got)
	}
}

// No check at all is not a pass: CI may simply not have registered them yet.
func TestGateStopsWhenThereIsNoCheckAtAll(t *testing.T) {
	got := Gate(Input{Reviews: []Review{approved("a")}})
	if len(got) != 1 || !strings.Contains(got[0], "--no-checks") {
		t.Errorf("got %v", got)
	}
	if got := Gate(Input{NoChecks: true, Reviews: []Review{approved("a")}}); len(got) != 0 {
		t.Errorf("--no-checks allows a commit with none: %v", got)
	}
}

func TestGateNoChecksNeverOverridesACheckThatExists(t *testing.T) {
	for _, c := range []Check{{Name: "b", Done: false}, {Name: "b", Done: true, Conclusion: "failure"}} {
		if got := Gate(Input{NoChecks: true, Checks: []Check{c}, Reviews: []Review{approved("a")}}); len(got) != 1 {
			t.Errorf("%+v must still block: %v", c, got)
		}
	}
}
