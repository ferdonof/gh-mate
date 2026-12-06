package plan

import (
	"errors"
	"strings"
	"testing"

	"gh-flow/internal/check"
	"gh-flow/internal/config"
)

func tags(list ...string) func(string) ([]string, error) {
	return func(prefix string) ([]string, error) {
		var out []string
		for _, t := range list {
			if strings.HasPrefix(t, prefix) {
				out = append(out, t)
			}
		}
		return out, nil
	}
}

var cfg = config.Config{Main: "main", Services: []string{"billing", "mailController"}}

func TestFeatureWithAJiraFlag(t *testing.T) {
	p, err := Build(Input{Kind: "feature", Args: []string{"login"}, Jira: "PROJ-31", Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "feature/proj-31-login" || p.Base != "develop" || p.Target != "develop" {
		t.Errorf("%+v", p)
	}
	if p.Title != "feat(PROJ-31): login" || !strings.Contains(p.Body, "PROJ-31") || p.Label != "" {
		t.Errorf("title=%q body=%q label=%q", p.Title, p.Body, p.Label)
	}
}

func TestFeatureWithTheKeyInTheName(t *testing.T) {
	p, err := Build(Input{Kind: "feature", Args: []string{"proj-31-user-login"}, Config: cfg})
	if err != nil || p.Branch != "feature/proj-31-user-login" || p.Title != "feat(PROJ-31): user login" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestJiraIsRequiredWhereTheModelSaysSo(t *testing.T) {
	for _, kind := range []string{"feature", "bugfix", "hotfix"} {
		if _, err := Build(Input{Kind: kind, Args: []string{"login"}, Config: cfg}); err == nil {
			t.Errorf("%s without a Jira key must fail", kind)
		}
	}
	p, err := Build(Input{Kind: "chore", Args: []string{"bump-deps"}, Config: cfg})
	if err != nil || p.Title != "chore: bump deps" || p.Branch != "chore/bump-deps" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestHotfixBranchesFromTheConfiguredMainAndCarriesTheLabel(t *testing.T) {
	c := config.Config{Main: "master"}
	p, err := Build(Input{Kind: "hotfix", Args: []string{"crash"}, Jira: "OPS-9", Config: c})
	if err != nil {
		t.Fatal(err)
	}
	if p.Base != "master" || p.Target != "master" || p.Label != "release-type/patch" {
		t.Errorf("%+v", p)
	}
}

func TestHostileInputIsRejectedBeforeAnythingElse(t *testing.T) {
	bad := []Input{
		{Kind: "feature", Args: []string{"--force"}, Jira: "PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"x;rm"}, Jira: "PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"UPPER"}, Jira: "PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"a/b"}, Jira: "PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"x"}, Jira: "-PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"x"}, Jira: "PROJ-1\nfoo", Config: cfg},
		{Kind: "feature", Args: []string{"x"}, Jira: "PROJ", Config: cfg},
		{Kind: "feature", Args: []string{strings.Repeat("a", 60)}, Jira: "PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"proj-1-"}, Config: cfg}, // a key and nothing else
		{Kind: "automated", Args: []string{"x"}, Config: cfg},
		{Kind: "develop", Args: []string{"x"}, Config: cfg},
		{Kind: "nope", Args: []string{"x"}, Config: cfg},
		{Kind: "feature", Args: nil, Jira: "PROJ-1", Config: cfg},
		{Kind: "feature", Args: []string{"a", "b"}, Jira: "PROJ-1", Config: cfg},
		{Kind: "chore", Args: []string{"x"}, Title: "bad\x1b[2Jtitle", Config: cfg},
		{Kind: "chore", Args: []string{"x"}, Title: strings.Repeat("t", 201), Config: cfg},
		{Kind: "chore", Args: []string{"x"}, Title: "  ", Config: cfg},
	}
	for i, in := range bad {
		if p, err := Build(in); err == nil {
			t.Errorf("case %d (%+v): expected an error, got %+v", i, in, p)
		}
	}
}

func TestATitleOverrideIsUsedAsIs(t *testing.T) {
	p, err := Build(Input{Kind: "chore", Args: []string{"x"}, Title: "chore: my own title", Config: cfg})
	if err != nil || p.Title != "chore: my own title" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestReleaseComputesTheNextVersionFromTheLatestTag(t *testing.T) {
	in := Input{Kind: "release", Args: []string{"billing", "minor"}, Config: cfg,
		Tags: tags("billing/1.4.0", "billing/1.9.2", "billing/1.10.0", "mailController/7.0.0")}
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "release/billing-1.11.0" || p.Base != "develop" || p.Target != "main" ||
		p.Label != "release-type/minor" || p.Title != "release: billing 1.11.0" ||
		p.Service != "billing" || p.Version.String() != "1.11.0" || p.PreviousTag != "billing/1.10.0" {
		t.Errorf("%+v", p)
	}
}

func TestReleaseServiceKeepsItsNameInTheTagPrefixAndIsLowercaseInTheBranch(t *testing.T) {
	p, err := Build(Input{Kind: "release", Args: []string{"mailcontroller", "major"}, Config: cfg, Tags: tags("mailController/7.0.0")})
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "release/mailcontroller-8.0.0" || p.Service != "mailController" {
		t.Errorf("%+v", p)
	}
}

func TestReleaseWithoutServices(t *testing.T) {
	c := config.Config{Main: "main"}
	p, err := Build(Input{Kind: "release", Args: []string{"patch"}, Config: c, Tags: tags("1.2.3")})
	if err != nil || p.Branch != "release/1.2.4" || p.Title != "release: 1.2.4" || p.Service != "" {
		t.Errorf("%+v %v", p, err)
	}
	if _, err := Build(Input{Kind: "release", Args: []string{"x", "patch"}, Config: c, Tags: tags("1.2.3")}); err == nil {
		t.Error("a service was given but .gh-flow lists none")
	}
}

func TestReleaseRefusesWhatItCannotComputeSafely(t *testing.T) {
	cases := map[string]Input{
		"unknown service":       {Kind: "release", Args: []string{"ghost", "minor"}, Config: cfg, Tags: tags()},
		"bad increment":         {Kind: "release", Args: []string{"billing", "huge"}, Config: cfg, Tags: tags("billing/1.0.0")},
		"missing increment":     {Kind: "release", Args: []string{"billing"}, Config: cfg, Tags: tags("billing/1.0.0")},
		"no previous tag":       {Kind: "release", Args: []string{"billing", "minor"}, Config: cfg, Tags: tags("mailController/1.0.0")},
		"flag as service":       {Kind: "release", Args: []string{"--force", "minor"}, Config: cfg, Tags: tags()},
		"tags cannot be listed": {Kind: "release", Args: []string{"billing", "minor"}, Config: cfg, Tags: func(string) ([]string, error) { return nil, errors.New("boom") }},
	}
	for name, in := range cases {
		if p, err := Build(in); err == nil {
			t.Errorf("%s: expected an error, got %+v", name, p)
		}
	}
}

// The branch gh flow start creates must pass gh flow check, or the tool would
// create PRs that its own gate rejects.
func TestAReleaseCreatedByStartPassesCheck(t *testing.T) {
	list := []string{"billing/1.4.0", "billing/1.9.2"}
	for _, incr := range []string{"major", "minor", "patch"} {
		p, err := Build(Input{Kind: "release", Args: []string{"billing", incr}, Config: cfg, Tags: tags(list...)})
		if err != nil {
			t.Fatal(err)
		}
		vs, err := check.Validate(check.Input{Head: p.Branch, Base: p.Target, Labels: []string{p.Label}, Config: cfg, Tags: tags(list...)})
		if err != nil || len(vs) != 0 {
			t.Errorf("%s: %v %v", incr, vs, err)
		}
	}
}
