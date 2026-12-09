package check

import (
	"errors"
	"strings"
	"testing"

	"gh-mate/internal/config"
)

var monorepo = config.Config{Main: "main", Services: []string{"billing", "mailController"}}
var single = config.Config{Main: "main"}

func latest(tags ...string) func(prefix string) ([]string, error) {
	return func(string) ([]string, error) { return tags, nil }
}

func rules(vs []Violation) string {
	var r []string
	for _, v := range vs {
		r = append(r, v.Rule)
	}
	return strings.Join(r, ",")
}

func run(t *testing.T, in Input) []Violation {
	t.Helper()
	if in.Tags == nil {
		in.Tags = latest("billing/1.4.0", "mailController/2.0.0")
	}
	vs, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestValidPRs(t *testing.T) {
	cases := []Input{
		{Head: "feature/proj-31-login", Base: "develop"},
		{Head: "bugfix/proj-7-crash", Base: "develop"},
		{Head: "chore/update-deps", Base: "develop"},
		{Head: "automated/sync-billing-1.5.0", Base: "develop"},
		{Head: "hotfix/proj-9-down", Base: "main", Labels: []string{"release-type/patch", "service/billing"}},
		{Head: "release/billing-1.5.0", Base: "main", Labels: []string{"release-type/minor"}},
		{Head: "release/mailcontroller-3.0.0", Base: "main", Labels: []string{"release-type/major"}},
	}
	for _, in := range cases {
		in.Config = monorepo
		if vs := run(t, in); len(vs) != 0 {
			t.Errorf("%s -> %s: unexpected %v", in.Head, in.Base, vs)
		}
	}
}

func TestWrongTarget(t *testing.T) {
	cases := []struct{ head, base, want string }{
		{"feature/proj-1-x", "main", "develop"},
		{"bugfix/proj-1-x", "main", "develop"},
		{"chore/x", "main", "develop"},
		{"automated/sync-x", "main", "develop"},
		{"release/billing-1.5.0", "develop", "main"},
		{"hotfix/proj-1-x", "develop", "main"},
	}
	for _, c := range cases {
		vs := run(t, Input{Head: c.head, Base: c.base, Config: monorepo, Labels: []string{"release-type/minor"}})
		if !strings.Contains(rules(vs), "target") {
			t.Errorf("%s -> %s: expected a target violation, got %v", c.head, c.base, vs)
			continue
		}
		for _, v := range vs {
			if v.Rule == "target" && !strings.Contains(v.Message, c.want) {
				t.Errorf("%s: message %q must name %s", c.head, v.Message, c.want)
			}
		}
	}
}

func TestMainBranchComesFromConfig(t *testing.T) {
	cfg := config.Config{Main: "master", Services: []string{"billing"}}
	in := Input{Head: "hotfix/proj-1-x", Base: "master", Config: cfg, Labels: []string{"release-type/patch"}}
	if vs := run(t, in); len(vs) != 0 {
		t.Errorf("master as main: %v", vs)
	}
	in.Base = "main"
	if !strings.Contains(rules(run(t, in)), "target") {
		t.Error("main must be rejected when the repository's main branch is master")
	}
}

func TestInvalidBranchNames(t *testing.T) {
	for _, head := range []string{"docs/readme", "readme", "feature/-x", "chore/Upper", "feature/proj-1-" + strings.Repeat("a", 60)} {
		vs := run(t, Input{Head: head, Base: "develop", Config: monorepo})
		if rules(vs) != "branch-name" {
			t.Errorf("%s: got %q", head, rules(vs))
		}
	}
}

func TestLabels(t *testing.T) {
	cases := []struct {
		head   string
		labels []string
		want   string
	}{
		{"release/billing-1.5.0", nil, "label"},
		{"release/billing-1.5.0", []string{"bug"}, "label"},
		{"release/billing-1.5.0", []string{"release-type/minor", "release-type/major"}, "label"},
		{"release/billing-1.5.0", []string{"release-type/huge"}, "label"},
		{"hotfix/proj-1-x", nil, "label"},
		{"hotfix/proj-1-x", []string{"release-type/minor"}, "label"},
		{"hotfix/proj-1-x", []string{"release-type/patch", "release-type/major"}, "label"},
	}
	for _, c := range cases {
		base := "main"
		vs := run(t, Input{Head: c.head, Base: base, Config: monorepo, Labels: c.labels})
		if !strings.Contains(rules(vs), c.want) {
			t.Errorf("%s %v: expected %q, got %q", c.head, c.labels, c.want, rules(vs))
		}
	}
	// other labels never hurt
	vs := run(t, Input{Head: "hotfix/proj-1-x", Base: "main", Config: monorepo, Labels: []string{"release-type/patch", "service/billing", "bug"}})
	if len(vs) != 0 {
		t.Errorf("unrelated labels must be ignored: %v", vs)
	}
}

func TestReleaseNameRules(t *testing.T) {
	cases := []struct {
		head string
		cfg  config.Config
		want string
	}{
		{"release/billing", monorepo, "release-name"},
		{"release/1.5.0", monorepo, "release-name"},
		{"release/unknown-1.5.0", monorepo, "release-name"},
		{"release/billing-1.5", monorepo, "release-name"},
		{"release/billing-1.5.0-rc1", monorepo, "release-name"},
		{"release/billing-1.5.0", single, "release-name"},
		{"release/1.5.0", single, ""},
	}
	for _, c := range cases {
		vs := run(t, Input{Head: c.head, Base: "main", Config: c.cfg, Labels: []string{"release-type/minor"}, Tags: latest("1.4.0", "billing/1.4.0")})
		got := rules(vs)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: expected %q, got %q (%v)", c.head, c.want, got, vs)
		}
	}
}

func TestStaleReleaseVersion(t *testing.T) {
	in := Input{Head: "release/billing-1.5.0", Base: "main", Config: monorepo, Labels: []string{"release-type/minor"},
		Tags: latest("billing/1.4.0", "billing/1.5.0")} // another release already took 1.5.0
	vs := run(t, in)
	if rules(vs) != "stale-version" {
		t.Fatalf("got %q", rules(vs))
	}
	for _, w := range []string{"1.5.0", "1.6.0", "billing"} {
		if !strings.Contains(vs[0].Message, w) {
			t.Errorf("message %q must mention %s", vs[0].Message, w)
		}
	}
	// wrong increment for the label
	in = Input{Head: "release/billing-1.5.0", Base: "main", Config: monorepo, Labels: []string{"release-type/major"}, Tags: latest("billing/1.4.0")}
	if rules(run(t, in)) != "stale-version" {
		t.Error("a major label must expect 2.0.0")
	}
	// correct major
	in.Head = "release/billing-2.0.0"
	if vs := run(t, in); len(vs) != 0 {
		t.Errorf("2.0.0 after 1.4.0 with major: %v", vs)
	}
}

func TestReleaseWithoutPreviousTagCannotBeVerified(t *testing.T) {
	in := Input{Head: "release/billing-1.0.0", Base: "main", Config: monorepo, Labels: []string{"release-type/major"}, Tags: latest()}
	if vs := run(t, in); len(vs) != 0 {
		t.Errorf("no previous tag: %v", vs)
	}
}

func TestOnlyTheServicesOwnTagsCount(t *testing.T) {
	in := Input{Head: "release/mailcontroller-2.1.0", Base: "main", Config: monorepo, Labels: []string{"release-type/minor"},
		Tags: latest("billing/9.9.9", "mailController/2.0.0")}
	if vs := run(t, in); len(vs) != 0 {
		t.Errorf("got %v", vs)
	}
}

func TestTagsAreRequestedWithTheServicePrefix(t *testing.T) {
	var got string
	in := Input{Head: "release/mailcontroller-2.1.0", Base: "main", Config: monorepo, Labels: []string{"release-type/minor"},
		Tags: func(prefix string) ([]string, error) { got = prefix; return []string{"mailController/2.0.0"}, nil }}
	run(t, in)
	if got != "mailController/" {
		t.Errorf("prefix = %q: the service must keep the name from .gh-mate", got)
	}
}

func TestFailsClosedWhenTagsCannotBeRead(t *testing.T) {
	in := Input{Head: "release/billing-1.5.0", Base: "main", Config: monorepo, Labels: []string{"release-type/minor"},
		Tags: func(string) ([]string, error) { return nil, errors.New("api down") }}
	if _, err := Validate(in); err == nil {
		t.Error("an error reading tags must be an error, never a pass")
	}
}

func TestAllViolationsAreReportedTogether(t *testing.T) {
	vs := run(t, Input{Head: "release/unknown-1.5.0", Base: "develop", Config: monorepo})
	got := rules(vs)
	for _, r := range []string{"target", "label", "release-name"} {
		if !strings.Contains(got, r) {
			t.Errorf("%q missing from %q", r, got)
		}
	}
}

func TestMessagesNeverCarryRawControlCharacters(t *testing.T) {
	esc := "\x1b[31mred\x1b[0m"
	cases := []Input{
		{Head: "feature/proj-1-x", Base: "dev" + esc, Config: monorepo},
		{Head: "release/billing-1.5.0", Base: "main", Config: monorepo, Labels: []string{"release-type/" + esc}},
		{Head: "release/billing-1.5.0", Base: "main", Config: monorepo, Labels: []string{"release-type/minor", "release-type/a\nb"}},
		{Head: "hotfix/proj-1-x", Base: "main", Config: monorepo, Labels: []string{"release-type/" + esc}},
	}
	for _, in := range cases {
		for _, v := range run(t, in) {
			if strings.ContainsAny(v.Message, "\x1b\n\r\t\x00") {
				t.Errorf("%s: message has raw control characters: %q", in.Head, v.Message)
			}
		}
	}
}

// Only release/* and hotfix/* enter the main branch: develop gets there through
// a release, never with a pull request of its own.
func TestDevelopIsNeverTheHeadOfAPR(t *testing.T) {
	for _, base := range []string{"main", "feature/other"} {
		vs := run(t, Input{Head: "develop", Base: base, Config: monorepo, Labels: []string{"release-type/patch"}})
		if rules(vs) != "target" || !strings.Contains(vs[0].Message, "gh mate start release") {
			t.Errorf("develop -> %s: got %v", base, vs)
		}
	}
}

var conventional = config.Config{Main: "main", Convention: "conventional"}

func subjects(s ...string) func() ([]string, error) {
	return func() ([]string, error) { return s, nil }
}

func TestConventionAppliesToTheTitleAndCommitsOfSquashedBranches(t *testing.T) {
	ok := subjects("feat: a", "test: b", "docs: c", "Merge branch 'develop'")
	for _, c := range []struct {
		head, title string
		commits     func() ([]string, error)
		want        string
	}{
		{"feature/x", "feat: add x", ok, ""},
		{"feature/x", "feat(ui)!: add x", ok, ""},
		{"bugfix/x", "fix: x", ok, ""},
		{"chore/x", "chore: x", ok, ""},
		{"feature/x", "Add x", ok, "title"},
		{"feature/x", "fix: add x", ok, "title"},
		{"feature/x", "feat: add x", subjects("feat: a", "oops"), "commits"},
	} {
		vs := run(t, Input{Head: c.head, Base: "develop", Config: conventional, Title: c.title, Commits: c.commits})
		if rules(vs) != c.want {
			t.Errorf("%s %q: got %v, want %q", c.head, c.title, vs, c.want)
		}
	}
	// Without a declared convention nothing changes.
	if vs := run(t, Input{Head: "feature/x", Base: "develop", Config: single, Title: "Add x"}); len(vs) != 0 {
		t.Errorf("got %v", vs)
	}
	// A release is merged, not squashed: its title and history stay as they are.
	for _, title := range []string{"release: 1.5.0", "RELEASE v1.5.0", "Spring release"} {
		if vs := run(t, Input{Head: "release/1.5.0", Base: "main", Config: conventional, Title: title, Labels: []string{"release-type/minor"}, Tags: latest("1.4.0")}); len(vs) != 0 {
			t.Errorf("title %q: got %v", title, vs)
		}
	}
}

func TestConventionFailsClosedWhenTheCommitsCannotBeRead(t *testing.T) {
	for _, commits := range []func() ([]string, error){nil, func() ([]string, error) { return nil, errors.New("boom") }} {
		if _, err := Validate(Input{Head: "feature/x", Base: "develop", Config: conventional, Title: "feat: x", Commits: commits}); err == nil {
			t.Error("expected an error")
		}
	}
}

func TestAHotfixOfAMonorepoNeedsExactlyOneServiceLabel(t *testing.T) {
	many := config.Config{Main: "main", Services: []string{"billing", "mailController"}}
	one := config.Config{Main: "main", Services: []string{"billing"}}
	for _, tc := range []struct {
		cfg    config.Config
		labels []string
		want   string
	}{
		{many, []string{"service/billing"}, ""},
		{many, []string{"Service/MailController", "bug"}, ""},
		{many, nil, "service-label"},
		{many, []string{"service/other"}, "service-label"},
		{many, []string{"service/billing", "service/mailController"}, "service-label"},
		{many, []string{"service/billing", "service/other"}, "service-label"},
		{many, []string{"service/\x1b[2J"}, "service-label"},
		{one, nil, ""},
		{one, []string{"service/other"}, ""},
	} {
		vs := run(t, Input{Head: "hotfix/x", Base: "main", Config: tc.cfg, Labels: append([]string{"release-type/patch"}, tc.labels...)})
		if got := rules(vs); got != tc.want {
			t.Errorf("services %v labels %q: rules = %q", tc.cfg.Services, tc.labels, got)
		}
		for _, v := range vs {
			if strings.Contains(v.Message, "\x1b") {
				t.Errorf("raw label in %q", v.Message)
			}
		}
	}
	// Only a hotfix depends on it.
	if vs := run(t, Input{Head: "feature/x", Base: "develop", Config: many}); len(vs) != 0 {
		t.Errorf("%v", vs)
	}
}

func TestSplitSupportReadsTheLineAndTheService(t *testing.T) {
	for _, c := range []struct {
		name     string
		services []string
		service  string
		ok       bool
	}{
		{"1.2", nil, "", true},
		{"billing-1.2", []string{"billing"}, "billing", true},
		{"billing-1.2", []string{"Billing"}, "Billing", true}, // the name as written in .gh-mate
		{"mail-controller-3.0", []string{"mail-controller", "billing"}, "mail-controller", true},
		{"billing-1.2", nil, "", false},               // there are no services
		{"1.2", []string{"billing"}, "", false},       // a monorepo names the service
		{"other-1.2", []string{"billing"}, "", false}, // unknown service
		{"1.2.3", nil, "", false},                     // a version is not a line
		{"billing-1.2.3", []string{"billing"}, "", false},
		{"billing-", []string{"billing"}, "", false},
	} {
		service, line, ok := SplitSupport(c.name, c.services)
		if ok != c.ok || service != c.service || (ok && line.String() == "") {
			t.Errorf("%q %v: got %q %v %v", c.name, c.services, service, line, ok)
		}
	}
	if _, line, _ := SplitSupport("billing-1.2", []string{"billing"}); line.String() != "1.2" {
		t.Errorf("line = %v", line)
	}
}

func TestASupportBranchIsNeverTheHeadOfAPR(t *testing.T) {
	for _, base := range []string{"main", "develop", "support/1.3"} {
		vs := run(t, Input{Head: "support/1.2", Base: base, Config: single})
		if rules(vs) != "target" || !strings.Contains(vs[0].Message, "never the head of a pull request") || !strings.Contains(vs[0].Message, "gh mate start hotfix --on support/1.2") {
			t.Errorf("support/1.2 -> %s: got %v", base, vs)
		}
	}
}

func TestAHotfixMayTargetASupportLineOfItsService(t *testing.T) {
	single := config.Config{Main: "main"}
	ok := func(in Input) {
		t.Helper()
		if vs := run(t, in); len(vs) != 0 {
			t.Errorf("%s -> %s: %v", in.Head, in.Base, vs)
		}
	}
	patch := []string{"release-type/patch"}
	ok(Input{Head: "hotfix/fix-x", Base: "support/1.2", Config: single, Labels: patch})
	ok(Input{Head: "hotfix/fix-x", Base: "support/billing-1.2", Config: monorepo, Labels: append([]string{"service/billing"}, patch...)})

	for _, c := range []struct {
		in   Input
		want string
	}{
		{Input{Head: "feature/x", Base: "support/1.2", Config: single}, "must target develop"},
		{Input{Head: "bugfix/x", Base: "support/1.2", Config: single}, "must target develop"},
		{Input{Head: "release/1.3.0", Base: "support/1.2", Config: single}, "must target main"},
		{Input{Head: "hotfix/fix-x", Base: "support/1.x", Config: single, Labels: patch}, "must target"},
		{Input{Head: "hotfix/fix-x", Base: "support/", Config: single, Labels: patch}, "must target"},
		{Input{Head: "hotfix/fix-x", Base: "support/1.2/x", Config: single, Labels: patch}, "must target"},
		{Input{Head: "hotfix/fix-x", Base: "support/billing-1.2", Config: single, Labels: patch}, "must target"},
		{Input{Head: "hotfix/fix-x", Base: "support/1.2", Config: monorepo, Labels: append([]string{"service/billing"}, patch...)}, "must target"},
		{Input{Head: "hotfix/fix-x", Base: "support/mailcontroller-1.2", Config: monorepo, Labels: append([]string{"service/billing"}, patch...)}, "billing"},
	} {
		vs := run(t, c.in)
		found := false
		for _, v := range vs {
			if v.Rule == "target" && strings.Contains(v.Message, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s -> %s: want a target violation with %q, got %v", c.in.Head, c.in.Base, c.want, vs)
		}
	}
}
