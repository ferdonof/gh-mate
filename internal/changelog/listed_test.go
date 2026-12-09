package changelog

import (
	"slices"
	"strings"
	"testing"
)

var crash = Entry{Number: 6, Head: "hotfix/crash"}

const doc = "# Changelog\n\n## 2.0.2 - 2026-01-02\n\n### Fixes\n- hotfix/other (#8)\n\n" +
	"## 2.0.1 - 2026-01-01\n\n### Fixes\n- hotfix/crash (#6)\n\n## 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n- hotfix/crash (#6)\n"

func TestListedSaysWhichSectionsListThePR(t *testing.T) {
	if got := Listed(doc, "", crash); !slices.Equal(got, []string{"2.0.1", "2.0.0"}) {
		t.Errorf("got %v", got)
	}
	for name, other := range map[string]string{
		"another service":              "## billing 1.0.0 - x\n- hotfix/crash (#6)\n",
		"another number":               "## mail 1.0.1 - x\n- hotfix/crash (#16)\n",
		"a number an old history used": "## mail 1.0.1 - x\n- Fix the parser (#6)\n",
	} {
		if got := Listed(other, "mail", crash); len(got) != 0 {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestDropRemovesOnlyWhatWasWrittenForThePR(t *testing.T) {
	const old = "## 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n"
	block := Section("", "2.0.1", "2026-01-01", "2.0.0", []Entry{crash})
	for name, c := range map[string]struct{ in, want string }{
		"its own section":         {"# Changelog\n\n" + block + "\n" + old, "# Changelog\n\n" + old},
		"an intro above it":       {Insert("# Changelog\n\nAll notable changes.\n\n- one rule\n", block), "# Changelog\n\nAll notable changes.\n\n- one rule\n\n"},
		"notes added by hand":     {block + "\n### Notes\nrestart it\n", "## 2.0.1 - 2026-01-01\n\n### Fixes\n\n### Notes\nrestart it\n"},
		"a section with others":   {old + "- hotfix/crash (#6)\n", old},
		"two with the same title": {"## 2.0.1 - a\n\n### Fixes\n- hotfix/other (#8)\n\n" + block, "## 2.0.1 - a\n\n### Fixes\n- hotfix/other (#8)\n\n"},
	} {
		version := "2.0.1"
		if name == "a section with others" {
			version = "2.0.0"
		}
		if got := Drop(c.in, "", version, crash); got != c.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

// The introduction of a changelog stays above every version.
func TestInsertPutsTheSectionBelowTheIntroduction(t *testing.T) {
	got := Insert("# Changelog\n\nAll notable changes.\n\n## 1.0.0 - x\n", "## 1.0.1 - y\n")
	if want := "# Changelog\n\nAll notable changes.\n\n## 1.0.1 - y\n\n## 1.0.0 - x\n"; got != want {
		t.Errorf("got %q", got)
	}
}

// A section whose layout was changed by hand still goes whole when taking the
// PR out leaves nothing but headings; any text left in it stays.
func TestDropLeavesNoEmptyHeadingsBehind(t *testing.T) {
	const old = "## billing 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n"
	for name, in := range map[string]string{
		"no blank line after the heading": "## billing 2.0.1 - d\n### Fixes\n- hotfix/crash (#6)\n\n" + old,
		"a blank line before the entry":   "## billing 2.0.1 - d\n\n### Fixes\n\n- hotfix/crash (#6)\n\n" + old,
		"last in the file":                old + "\n## billing 2.0.1 - d\n### Fixes\n- hotfix/crash (#6)\n",
	} {
		got := Drop(in, "billing", "2.0.1", crash)
		if strings.Contains(got, "2.0.1") || strings.Count(got, "### Fixes") != 1 {
			t.Errorf("%s: got %q", name, got)
		}
		if !strings.Contains(got, "- bugfix/x (#2)") {
			t.Errorf("%s: lost the other version: %q", name, got)
		}
	}
	for _, text := range []string{"restart it first", "#12 was fixed by hand", "####"} {
		kept := "## billing 2.0.1 - d\n### Fixes\n- hotfix/crash (#6)\n\n" + text + "\n"
		if got := Drop(kept, "billing", "2.0.1", crash); !strings.Contains(got, text) || !strings.Contains(got, "## billing 2.0.1") {
			t.Errorf("text added by hand must stay under its version: %q", got)
		}
	}
}
