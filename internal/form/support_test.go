package form

import (
	"slices"
	"strings"
	"testing"

	"gh-mate/internal/config"
)

func TestMissingForASupportLine(t *testing.T) {
	mono := config.Config{Services: []string{"billing"}}
	for _, tc := range []struct {
		cfg        config.Config
		branchOnly bool
		args       string
		want       bool
	}{
		{args: "support", want: true},
		{args: "support 1.2", want: false},
		{args: "support", branchOnly: true, want: false},
		{cfg: mono, args: "support", want: true},
		{cfg: mono, args: "support billing", want: true},
		{cfg: mono, args: "support 1.2", want: true}, // the service is still missing
		{cfg: mono, args: "support billing 1.2", want: false},
	} {
		o := Options{Args: strings.Fields(tc.args), Config: tc.cfg, BranchOnly: tc.branchOnly}
		if got := Missing(o); got != tc.want {
			t.Errorf("Missing(%q, services %v, branchOnly %v) = %v", tc.args, tc.cfg.Services, tc.branchOnly, got)
		}
	}
}

func TestPreviewOfASupportLineNamesItsTag(t *testing.T) {
	tags := func(prefix string) ([]string, error) {
		return []string{prefix + "1.2.0", prefix + "1.2.3", prefix + "2.0.0"}, nil
	}
	s := newState(Options{Tags: tags, Config: config.Config{Services: []string{"billing"}}})
	s.kind, s.service = "support", "billing"
	if got := s.preview(); got != "Branch: support/..." {
		t.Errorf("preview without a line = %q", got)
	}
	s.line = "1.2"
	if got := s.preview(); got != "Branch support/billing-1.2, from the tag billing/1.2.3" {
		t.Errorf("preview = %q", got)
	}
	if got := s.args(); !slices.Equal(got, []string{"support", "billing", "1.2"}) {
		t.Errorf("args = %v", got)
	}
	if err := s.validLine("9.9"); err == nil || !strings.Contains(err.Error(), "9.9") {
		t.Errorf("a line without a tag = %v", err)
	}
}

func TestPreviewOfAnAutomaticReleaseClaimsNoVersion(t *testing.T) {
	s := newState(Options{Tags: func(string) ([]string, error) { return []string{"1.0.0"}, nil }})
	s.kind, s.bump = "release", "auto"
	if got := s.preview(); !strings.Contains(got, "merged pull requests") || strings.Contains(got, "1.0") {
		t.Errorf("preview = %q", got)
	}
	if !slices.Contains(increments, "auto") || increments[0] != "major" {
		t.Errorf("auto is offered, and is not the default: %v", increments)
	}
}
