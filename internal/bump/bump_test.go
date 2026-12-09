package bump

import "testing"

func TestTheDefaultFollowsTheBranchType(t *testing.T) {
	for head, want := range map[string]Level{
		"feature/login":      Minor,
		"bugfix/crash":       Patch,
		"hotfix/crash":       Patch,
		"chore/readme":       None,
		"experiment/foo":     Patch, // not in the model: it is code, so it counts
		"feature":            Patch, // no type before a slash
		"":                   Patch,
		"feature/a/b/c":      Minor,
		"FEATURE/shouting":   Patch, // types are lowercase, exactly
		"feature-x/y":        Patch,
		"chore/bump/major":   None, // a name that looks like a label is only a name
		"bugfix/bump/minor":  Patch,
		"feature/bump/major": Minor,
	} {
		if got := Of(nil, head); got != want {
			t.Errorf("Of(nil, %q) = %v, want %v", head, got, want)
		}
	}
}

func TestALabelOverridesTheDefaultForAnyType(t *testing.T) {
	for _, c := range []struct {
		head   string
		labels []string
		want   Level
	}{
		{"feature/x", []string{"bump/major"}, Major},
		{"feature/x", []string{"bump/patch"}, Patch},
		{"feature/x", []string{"bump/none"}, None},
		{"chore/x", []string{"bump/minor"}, Minor},
		{"bugfix/x", []string{"bump/major"}, Major},
		{"hotfix/x", []string{"bump/none"}, None},
		{"feature/x", []string{"bug", "bump/patch", "documentation"}, Patch},
	} {
		if got := Of(c.labels, c.head); got != c.want {
			t.Errorf("Of(%q, %q) = %v, want %v", c.labels, c.head, got, c.want)
		}
	}
}

// The labels come from outside: only the four exact spellings count, and
// anything else leaves the default of the branch type.
func TestOnlyTheExactLabelsCount(t *testing.T) {
	for _, label := range []string{
		"bump/MAJOR", "Bump/major", "bump/major ", " bump/major", "bump/major\n", "bump/", "bump", "bump/huge",
		"bumper/major", "bump/major/extra", "bump//major", "release-type/major", "bump/\x1b[31mmajor", "bump/major\u009b", "",
	} {
		if got := Of([]string{label}, "bugfix/x"); got != Patch {
			t.Errorf("label %q changed the decision to %v: it must be ignored", label, got)
		}
	}
}

func TestSeveralLabelsTheHighestWins(t *testing.T) {
	if got := Of([]string{"bump/patch", "bump/major", "bump/none"}, "feature/x"); got != Major {
		t.Errorf("got %v", got)
	}
	if got := Of([]string{"bump/none", "bump/patch"}, "feature/x"); got != Patch {
		t.Errorf("got %v", got)
	}
	// an ignored label does not make the others count for less
	if got := Of([]string{"bump/huge", "bump/none"}, "feature/x"); got != None {
		t.Errorf("got %v", got)
	}
}

func TestDecideTakesTheHighestAndCountsEachLevel(t *testing.T) {
	r := Decide([]PR{
		{Head: "feature/a"},
		{Head: "feature/b"},
		{Head: "bugfix/c"},
		{Head: "chore/d"},
		{Head: "feature/e", Labels: []string{"bump/none"}},
	})
	if r.Level != Minor || r.Counts[Minor] != 2 || r.Counts[Patch] != 1 || r.Counts[None] != 2 || r.Counts[Major] != 0 || r.PRs != 5 {
		t.Errorf("%+v", r)
	}
	r = Decide([]PR{{Head: "bugfix/a"}, {Head: "feature/b", Labels: []string{"bump/major"}}})
	if r.Level != Major {
		t.Errorf("%+v", r)
	}
}

func TestDecideWithNothingToReleaseIsNone(t *testing.T) {
	if r := Decide(nil); r.Level != None || r.PRs != 0 {
		t.Errorf("no PR: %+v", r)
	}
	if r := Decide([]PR{{Head: "chore/a"}, {Head: "feature/b", Labels: []string{"bump/none"}}}); r.Level != None || r.PRs != 2 {
		t.Errorf("only decisions of none: %+v", r)
	}
}

func TestLevelNamesAndTheLabelOfADecision(t *testing.T) {
	for _, c := range []struct {
		l         Level
		name, lbl string
		incr      string
	}{
		{Major, "major", "bump/major", "major"},
		{Minor, "minor", "bump/minor", "minor"},
		{Patch, "patch", "bump/patch", "patch"},
		{None, "none", "bump/none", ""},
	} {
		if c.l.String() != c.name || Label(c.l) != c.lbl || c.l.Increment() != c.incr {
			t.Errorf("%v: %q %q %q", c.l, c.l.String(), Label(c.l), c.l.Increment())
		}
	}
}

func TestParseAcceptsTheFourNamesOnly(t *testing.T) {
	for name, want := range map[string]Level{"major": Major, "minor": Minor, "patch": Patch, "none": None} {
		if got, ok := Parse(name); !ok || got != want {
			t.Errorf("Parse(%q) = %v, %v", name, got, ok)
		}
	}
	for _, bad := range []string{"", "Major", "huge", "major ", "bump/major", "auto"} {
		if _, ok := Parse(bad); ok {
			t.Errorf("Parse(%q) must fail", bad)
		}
	}
}

func TestExplicitSaysWhetherALabelDecidedIt(t *testing.T) {
	for _, c := range []struct {
		labels []string
		want   Level
		ok     bool
	}{
		{nil, None, false},
		{[]string{"bug", "bump/huge", "bump/MAJOR"}, None, false},
		{[]string{"bump/minor"}, Minor, true},
		{[]string{"bump/none"}, None, true}, // a decision of none is still a decision
		{[]string{"bump/patch", "bump/major"}, Major, true},
	} {
		if got, ok := Explicit(c.labels); got != c.want || ok != c.ok {
			t.Errorf("Explicit(%q) = %v, %v; want %v, %v", c.labels, got, ok, c.want, c.ok)
		}
	}
}
