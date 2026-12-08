package form

import (
	"errors"
	"strings"
	"testing"

	"gh-mate/internal/config"
)

func TestMissing(t *testing.T) {
	mono := config.Config{Services: []string{"billing"}}
	for _, tc := range []struct {
		cfg        config.Config
		branchOnly bool
		args       string
		want       bool
	}{
		{args: "", want: true},
		{args: "feature", want: true},
		{args: "feature/", want: true},
		{args: "feature/login", want: false},
		{args: "hotfix login", want: false},
		{args: "nonsense", want: false},
		{args: "release", want: true},
		{args: "release minor", want: false},
		{args: "release", branchOnly: true, want: false},
		{cfg: mono, args: "release", want: true},
		{cfg: mono, args: "release Billing", want: true},
		{cfg: mono, args: "release minor", want: true},
		{cfg: mono, args: "release other", want: false},
		{cfg: mono, args: "release billing minor", want: false},
	} {
		o := Options{Args: strings.Fields(tc.args), Config: tc.cfg, BranchOnly: tc.branchOnly}
		if got := Missing(o); got != tc.want {
			t.Errorf("Missing(%q, services %v, branchOnly %v) = %v", tc.args, tc.cfg.Services, tc.branchOnly, got)
		}
	}
}

func TestPreviewFollowsWhatIsTyped(t *testing.T) {
	s := newState(Options{Config: config.Config{Convention: "conventional"}})
	s.kind, s.name = "feature", "Crear Login"
	if got := s.preview(); got != "Branch: feature/crear-login" {
		t.Errorf("preview = %q", got)
	}
	s.name = "fix: crear login"
	if got := s.preview(); !strings.Contains(got, `starts with "feat:"`) || s.validName(s.name) == nil {
		t.Errorf("preview = %q", got)
	}
	s.name = ""
	if got := s.preview(); got != "Branch: feature/..." || s.validName("") == nil {
		t.Errorf("preview of nothing = %q", got)
	}
}

func TestPreviewNeverCarriesTerminalSequencesFromOutside(t *testing.T) {
	calls := 0
	s := newState(Options{
		Tags: func(string) ([]string, error) {
			calls++
			return nil, errors.New("boom \x1b]0;owned\x07\n" + strings.Repeat("x", 500))
		},
		Clean: func(s string) string { return strings.NewReplacer("\x1b", "?", "\x07", "?", "\n", "?").Replace(s) },
	})
	s.kind, s.bump = "release", "minor"
	got := s.preview()
	if strings.ContainsAny(got, "\x1b\x07\n") || len([]rune(got)) > maxPreview {
		t.Errorf("preview = %q", got)
	}
	s.preview()
	if calls != 1 {
		t.Errorf("the tags were read %d times", calls)
	}
}

func TestMissingForAHotfix(t *testing.T) {
	many := config.Config{Services: []string{"billing", "mail"}}
	one := config.Config{Services: []string{"billing"}}
	for _, tc := range []struct {
		cfg                 config.Config
		args                string
		askService, askName bool
	}{
		{many, "hotfix", true, true},
		{many, "hotfix/", true, true},
		{many, "hotfix Billing", false, true},
		{many, "hotfix/billing", false, true},
		{many, "hotfix billing crash", false, false},
		{many, "hotfix other crash", false, false}, // plan.Build says what is wrong
		{many, "hotfix crash", false, false},
		{one, "hotfix", false, true},
		{one, "hotfix billing", false, false},
	} {
		s := newState(Options{Args: strings.Fields(tc.args), Config: tc.cfg})
		if s.askService != tc.askService || s.askName != tc.askName {
			t.Errorf("%q, services %v: service %v, name %v", tc.args, tc.cfg.Services, s.askService, s.askName)
		}
	}
}
