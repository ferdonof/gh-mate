package form

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		{args: "release auto", want: false},
		{cfg: mono, args: "release auto", want: true}, // the service is still missing
		{cfg: mono, args: "release billing auto", want: false},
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

// The preview is rebuilt inside the key loop of the form: a tag read that does
// not answer must not hold Esc, and its result must show once it arrives.
func TestASlowTagReadNeverHoldsTheForm(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	s := newState(Options{Tags: func(string) ([]string, error) {
		calls.Add(1)
		<-release
		return []string{"1.0.0"}, nil
	}})
	s.wait = 20 * time.Millisecond
	s.kind, s.bump = "release", "minor"

	start := time.Now()
	got := s.preview()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("the preview held the form for %v", elapsed)
	}
	if !strings.Contains(got, "reading the tags") {
		t.Errorf("preview = %q", got)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(got, "1.1.0") {
		if time.Now().After(deadline) {
			t.Fatalf("the tags never showed: %q", got)
		}
		time.Sleep(10 * time.Millisecond)
		got = s.preview()
	}
	if calls.Load() != 1 {
		t.Errorf("the tags were read %d times", calls.Load())
	}
}

// A --title whose prefix is not the one of the branch type makes every name
// wrong; with the type fixed there is nothing to change in the form, so the
// command must say it before asking anything.
func TestATitleThatContradictsTheFixedTypeIsRefusedBeforeTheForm(t *testing.T) {
	o := Options{Args: []string{"feature"}, Title: "fix: crash on login", Config: config.Config{Convention: "conventional"}}
	if !Missing(o) {
		t.Fatal("the name is missing, so the form would open")
	}
	done := make(chan error, 1)
	go func() { _, err := Run(context.Background(), o); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), `starts with "feat:"`) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the form opened with a title that no name can satisfy")
	}
}

// What was already accepted stays accepted: a title that fits the type, one
// with no prefix, and a type that is still to be chosen.
func TestTitleFitsKeepsWhatWasAccepted(t *testing.T) {
	conventional := config.Config{Convention: "conventional"}
	for name, o := range map[string]Options{
		"prefix of the type":   {Args: []string{"feature"}, Title: "feat: login", Config: conventional},
		"no prefix":            {Args: []string{"feature"}, Title: "login", Config: conventional},
		"type still to choose": {Title: "fix: login", Config: conventional},
		"no title":             {Args: []string{"feature"}, Config: conventional},
	} {
		if err := newState(o).titleFits(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
