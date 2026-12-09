package model

import (
	"strings"
	"testing"
)

func TestTableMatchesDesign(t *testing.T) {
	cases := []struct {
		kind                        string
		base, target, merge, prefix string
		label                       string
	}{
		{"feature", "develop", "develop", "squash", "feat", ""},
		{"bugfix", "develop", "develop", "squash", "fix", ""},
		{"chore", "develop", "develop", "squash", "chore", ""},
		{"release", "develop", "main", "merge", "release", "release-type/<bump>"},
		{"hotfix", "main", "main", "squash", "fix", "release-type/patch"},
		{"automated", "", "develop", "merge", "", ""},
	}
	for _, c := range cases {
		d, ok := Lookup(c.kind)
		if !ok {
			t.Fatalf("%s: missing from table", c.kind)
		}
		if d.Base != c.base || d.Target != c.target || d.Merge != c.merge ||
			d.TitlePrefix != c.prefix || d.Label != c.label {
			t.Errorf("%s: got %+v", c.kind, d)
		}
	}
	d, ok := Lookup("develop")
	if !ok || d.Base != "" || d.Target != "" || d.Merge != "" || d.Label != "" {
		t.Errorf("develop: got %+v ok=%v", d, ok)
	}
	if _, ok := Lookup("docs"); ok {
		t.Error("docs must not be in the table")
	}
}

// No card or key is needed: any name that follows the convention is valid.
func TestParseAcceptsAnyKebabName(t *testing.T) {
	for _, b := range []string{"feature/login", "bugfix/crash", "hotfix/urgent", "feature/proj-31"} {
		if _, err := Parse(b); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}
}

func TestResolveMainBranch(t *testing.T) {
	if got := ResolveBranch("main", "master"); got != "master" {
		t.Errorf("main -> %q", got)
	}
	if got := ResolveBranch("develop", "master"); got != "develop" {
		t.Errorf("develop -> %q", got)
	}
}

func TestParseValid(t *testing.T) {
	cases := []struct{ branch, kind, name string }{
		{"feature/proj-31-login", "feature", "proj-31-login"},
		{"bugfix/abc1-7-fix.x", "bugfix", "abc1-7-fix.x"},
		{"chore/update-deps", "chore", "update-deps"},
		{"release/billing-1.5.0", "release", "billing-1.5.0"},
		{"hotfix/proj-9-crash", "hotfix", "proj-9-crash"},
		{"automated/sync-billing-1.5.0", "automated", "sync-billing-1.5.0"},
		{"develop", "develop", ""},
	}
	for _, c := range cases {
		p, err := Parse(c.branch)
		if err != nil {
			t.Errorf("%s: unexpected error %v", c.branch, err)
			continue
		}
		if p.Kind != c.kind || p.Name != c.name {
			t.Errorf("%s: got %+v", c.branch, p)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	long := "chore/" + strings.Repeat("a", 58) // 64 chars
	cases := []struct{ branch, want string }{
		{"docs/readme", "unknown branch type"},
		{"readme", "expected <type>/<name>"},
		{"feature/", "invalid name"},
		{"chore/Upper", "invalid name"},
		{"chore/-lead", "invalid name"},
		{"chore/a_b", "invalid name"},
		{"chore/a b", "invalid name"},
		{long, "at most 63"},
		{"develop/x", "unknown branch type"},
	}
	for _, c := range cases {
		_, err := Parse(c.branch)
		if err == nil {
			t.Errorf("%s: expected error containing %q", c.branch, c.want)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.branch, err, c.want)
		}
	}
}

func TestParseLengthBoundary(t *testing.T) {
	ok63 := "chore/" + strings.Repeat("a", 57)
	if _, err := Parse(ok63); err != nil {
		t.Errorf("63 chars must be valid: %v", err)
	}
}

// A support branch is a long-lived line, like develop: it has no base or target
// of its own and is never the head of a PR.
func TestSupportIsALongLivedBranchWithNoDefaults(t *testing.T) {
	d, ok := Lookup("support")
	if !ok || d.Base != "" || d.Target != "" || d.Merge != "" || d.Label != "" || d.TitlePrefix != "" {
		t.Errorf("support: got %+v ok=%v", d, ok)
	}
	for _, b := range []string{"support/1.2", "support/billing-1.2"} {
		p, err := Parse(b)
		if err != nil || p.Kind != "support" {
			t.Errorf("%s: %+v %v", b, p, err)
		}
	}
	for _, b := range []string{"support", "support/", "support/1.2/x", "support/-1", "Support/1.2"} {
		if _, err := Parse(b); err == nil {
			t.Errorf("%q must be refused", b)
		}
	}
}
