package release

import (
	"errors"
	"strings"
	"testing"

	"gh-mate/internal/config"
)

const (
	merge = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	other = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func lister(tags ...Tag) func(string) ([]Tag, error) {
	return func(prefix string) ([]Tag, error) {
		var out []Tag
		for _, t := range tags {
			if strings.HasPrefix(t.Name, prefix) {
				out = append(out, t)
			}
		}
		return out, nil
	}
}

var cfg = config.Config{Main: "main", Services: []string{"billing", "mailController"}}

func releasePR(head string, labels ...string) PR {
	return PR{Head: head, Base: "main", Merged: true, MergeSHA: merge, Labels: labels}
}

func TestReleaseTagsTheMergeCommitWithTheVersionOfTheBranch(t *testing.T) {
	r, err := Decide(Input{PR: releasePR("release/billing-1.5.0", "release-type/minor"), Config: cfg,
		Tags: lister(Tag{"billing/1.4.0", other}, Tag{"mailController/9.0.0", other})})
	if err != nil {
		t.Fatal(err)
	}
	if r.Tag != "billing/1.5.0" || r.Service != "billing" || r.Version.String() != "1.5.0" || r.Commit != merge || r.AlreadyTagged ||
		r.SyncBranch != "automated/sync-billing-1.5.0" || r.Kind != "release" {
		t.Errorf("%+v", r)
	}
}

func TestTheServiceKeepsItsCaseInTheTagAndIsLowercaseInTheSyncBranch(t *testing.T) {
	r, err := Decide(Input{PR: releasePR("release/mailcontroller-10.0.0", "release-type/major"), Config: cfg, Tags: lister(Tag{"mailController/9.1.0", other})})
	if err != nil || r.Tag != "mailController/10.0.0" || r.SyncBranch != "automated/sync-mailcontroller-10.0.0" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestTaggingTwiceIsHarmlessButAnotherCommitIsRefused(t *testing.T) {
	pr := releasePR("release/billing-1.5.0", "release-type/minor")
	r, err := Decide(Input{PR: pr, Config: cfg, Tags: lister(Tag{"billing/1.4.0", other}, Tag{"billing/1.5.0", merge})})
	if err != nil || !r.AlreadyTagged || r.Tag != "billing/1.5.0" {
		t.Errorf("a tag already on the merge commit is a rerun, not an error: %+v %v", r, err)
	}
	_, err = Decide(Input{PR: pr, Config: cfg, Tags: lister(Tag{"billing/1.5.0", other})})
	if err == nil || !strings.Contains(err.Error(), "another commit") {
		t.Errorf("a tag on another commit must stop everything: %v", err)
	}
	_, err = Decide(Input{PR: pr, Config: cfg, Tags: lister(Tag{"billing/1.5.0", ""})})
	if err == nil {
		t.Error("a tag whose commit cannot be read must not be assumed to be ours")
	}
}

func TestAStaleVersionStopsBeforeCreatingAnything(t *testing.T) {
	_, err := Decide(Input{PR: releasePR("release/billing-1.5.0", "release-type/minor"), Config: cfg, Tags: lister(Tag{"billing/1.5.0", other}, Tag{"billing/1.6.0", other})})
	if err == nil {
		t.Fatal("expected an error")
	}
	_, err = Decide(Input{PR: releasePR("release/billing-1.5.0", "release-type/minor"), Config: cfg, Tags: lister(Tag{"billing/1.7.0", other})})
	if err == nil || !strings.Contains(err.Error(), "stale-version") {
		t.Errorf("err = %v", err)
	}
}

func TestHotfixIncrementsThePatchOfTheLatestTag(t *testing.T) {
	c := config.Config{Main: "main", Services: []string{"billing"}}
	r, err := Decide(Input{PR: releasePR("hotfix/ops-9-crash", "release-type/patch"), Config: c, Tags: lister(Tag{"billing/1.5.0", other}, Tag{"billing/1.4.9", other})})
	if err != nil || r.Tag != "billing/1.5.1" || r.Kind != "hotfix" || r.SyncBranch != "automated/sync-billing-1.5.1" {
		t.Errorf("%+v %v", r, err)
	}
	// Without services the tags have no prefix.
	r, err = Decide(Input{PR: releasePR("hotfix/ops-9-crash", "release-type/patch"), Config: config.Config{Main: "main"}, Tags: lister(Tag{"2.0.0", other})})
	if err != nil || r.Tag != "2.0.1" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestHotfixRerunFindsItsOwnTagInsteadOfIncrementingAgain(t *testing.T) {
	c := config.Config{Main: "main", Services: []string{"billing"}}
	r, err := Decide(Input{PR: releasePR("hotfix/ops-9-crash", "release-type/patch"), Config: c, Tags: lister(Tag{"billing/1.5.0", other}, Tag{"billing/1.5.1", merge})})
	if err != nil || !r.AlreadyTagged || r.Tag != "billing/1.5.1" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestHotfixWithSeveralServicesTagsTheOneOfItsLabel(t *testing.T) {
	r, err := Decide(Input{PR: releasePR("hotfix/ops-9-crash", "release-type/patch", "service/mailcontroller"), Config: cfg,
		Tags: lister(Tag{"billing/1.5.0", other}, Tag{"mailController/9.0.0", other})})
	if err != nil || r.Tag != "mailController/9.0.1" || r.Service != "mailController" || r.SyncBranch != "automated/sync-mailcontroller-9.0.1" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestHotfixWithSeveralServicesAndNoServiceLabelIsRefused(t *testing.T) {
	_, err := Decide(Input{PR: releasePR("hotfix/ops-9-crash", "release-type/patch"), Config: cfg, Tags: lister(Tag{"billing/1.5.0", other})})
	if err == nil || !strings.Contains(err.Error(), "service/billing") {
		t.Errorf("err = %v", err)
	}
}

func TestRefusesWhatIsNotAMergedReleaseOrHotfixOnMain(t *testing.T) {
	good := releasePR("release/billing-1.5.0", "release-type/minor")
	tags := lister(Tag{"billing/1.4.0", other})
	mut := map[string]func(PR) PR{
		"not merged":         func(p PR) PR { p.Merged = false; return p },
		"no merge commit":    func(p PR) PR { p.MergeSHA = ""; return p },
		"wrong base":         func(p PR) PR { p.Base = "develop"; return p },
		"feature branch":     func(p PR) PR { p.Head = "feature/proj-1-x"; return p },
		"automated branch":   func(p PR) PR { p.Head = "automated/sync-x"; return p },
		"no label":           func(p PR) PR { p.Labels = nil; return p },
		"two labels":         func(p PR) PR { p.Labels = []string{"release-type/minor", "release-type/major"}; return p },
		"unknown service":    func(p PR) PR { p.Head = "release/ghost-1.0.0"; return p },
		"hostile branch":     func(p PR) PR { p.Head = "release/--x-1.0.0"; return p },
		"hotfix wrong label": func(p PR) PR { p.Head = "hotfix/ops-1-x"; p.Labels = []string{"release-type/minor"}; return p },
	}
	for name, f := range mut {
		if r, err := Decide(Input{PR: f(good), Config: cfg, Tags: tags}); err == nil {
			t.Errorf("%s: expected an error, got %+v", name, r)
		}
	}
}

func TestFailsClosedWhenTagsCannotBeRead(t *testing.T) {
	_, err := Decide(Input{PR: releasePR("release/billing-1.5.0", "release-type/minor"), Config: cfg,
		Tags: func(string) ([]Tag, error) { return nil, errors.New("boom") }})
	if err == nil {
		t.Error("an unreadable tag list must never look like 'no tags'")
	}
}

func linePR(head, base string, labels ...string) PR {
	return PR{Head: head, Base: base, Merged: true, MergeSHA: merge, Labels: labels}
}

func TestAHotfixMergedIntoASupportLineTagsTheNextPatchOfThatLineWithNoSyncBranch(t *testing.T) {
	single := config.Config{Main: "main"}
	r, err := Decide(Input{PR: linePR("hotfix/fix-x", "support/1.2", "release-type/patch"), Config: single,
		Tags: lister(Tag{"1.2.0", other}, Tag{"1.2.3", other}, Tag{"1.3.0", other}, Tag{"2.0.1", other})})
	if err != nil || r.Tag != "1.2.4" || r.Version.String() != "1.2.4" || r.Commit != merge || r.SyncBranch != "" || !r.Support || r.Base != "support/1.2" || r.Kind != "hotfix" {
		t.Errorf("1.3.0 and 2.0.1 are other lines: %+v %v", r, err)
	}
	r, err = Decide(Input{PR: linePR("hotfix/fix-x", "support/billing-1.2", "release-type/patch", "service/billing"), Config: cfg,
		Tags: lister(Tag{"billing/1.2.7", other}, Tag{"billing/1.3.0", other}, Tag{"mailController/1.2.9", other})})
	if err != nil || r.Tag != "billing/1.2.8" || r.Service != "billing" || r.SyncBranch != "" {
		t.Errorf("%+v %v", r, err)
	}
	// Into main it is what it always was.
	r, err = Decide(Input{PR: releasePR("hotfix/fix-x", "release-type/patch"), Config: single, Tags: lister(Tag{"1.2.3", other}, Tag{"2.0.1", other})})
	if err != nil || r.Tag != "2.0.2" || r.SyncBranch != "automated/sync-2.0.2" || r.Support || r.Base != "main" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestATagRerunOnASupportLineFindsItsOwnTag(t *testing.T) {
	r, err := Decide(Input{PR: linePR("hotfix/fix-x", "support/1.2", "release-type/patch"), Config: config.Config{Main: "main"},
		Tags: lister(Tag{"1.2.3", other}, Tag{"1.2.4", merge})})
	if err != nil || r.Tag != "1.2.4" || !r.AlreadyTagged || r.SyncBranch != "" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestOnlyAHotfixOfItsOwnServiceIsTaggedOnASupportLine(t *testing.T) {
	single := config.Config{Main: "main"}
	for _, c := range []struct {
		name string
		in   Input
		want string
	}{
		{"release into a line", Input{PR: linePR("release/1.3.0", "support/1.2", "release-type/minor"), Config: single}, "not into the main branch"},
		{"a line nobody can parse", Input{PR: linePR("hotfix/fix-x", "support/1.x", "release-type/patch"), Config: single}, "not into the main branch"},
		{"a line of another service", Input{PR: linePR("hotfix/fix-x", "support/mailcontroller-1.2", "release-type/patch", "service/billing"), Config: cfg}, "billing"},
		{"a line without a tag", Input{PR: linePR("hotfix/fix-x", "support/1.2", "release-type/patch"), Config: single}, "no tag"},
	} {
		c.in.Tags = lister(Tag{"1.9.0", other}, Tag{"billing/1.2.0", other})
		if _, err := Decide(c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}
