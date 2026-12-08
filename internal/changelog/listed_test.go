package changelog

import (
	"slices"
	"testing"
)

const doc = "# Changelog\n\n## 2.0.2 - 2026-01-02\n\n### Fixes\n- hotfix/other (#8)\n\n" +
	"## 2.0.1 - 2026-01-01\n\n### Fixes\n- hotfix/crash (#6)\n\n## 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n- hotfix/crash (#6)\n"

func TestListedSaysWhichSectionsListAPR(t *testing.T) {
	if got := Listed(doc, "", 6); !slices.Equal(got, []string{"2.0.1", "2.0.0"}) {
		t.Errorf("got %v", got)
	}
	if got := Listed("## billing 1.0.0 - x\n- a (#6)\n## mail 1.0.1 - x\n- b (#16)\n", "mail", 6); len(got) != 0 {
		t.Errorf("another service and another number: %v", got)
	}
}

func TestDropTakesThePRAwayAndAnEmptiedSectionWithIt(t *testing.T) {
	want := "# Changelog\n\n## 2.0.2 - 2026-01-02\n\n### Fixes\n- hotfix/other (#8)\n\n## 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n- hotfix/crash (#6)\n"
	if got := Drop(doc, "", "2.0.1", 6); got != want {
		t.Errorf("got %q", got)
	}
	want = "## 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n"
	if got := Drop("## 2.0.0 - 2025-12-01\n\n### Fixes\n- bugfix/x (#2)\n- hotfix/crash (#6)\n", "", "2.0.0", 6); got != want {
		t.Errorf("got %q", got)
	}
}
