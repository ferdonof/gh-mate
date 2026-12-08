package changelog

import (
	"strings"
	"testing"
)

func TestSectionListsTheMergedBranchesGroupedByType(t *testing.T) {
	got := Section("billing", "1.5.0", "2026-12-06", "billing/1.4.0", []Entry{
		{Number: 14, Head: "chore/bump-deps"},
		{Number: 12, Head: "feature/proj-31-login"},
		{Number: 13, Head: "bugfix/proj-40-crash"},
	})
	want := `## billing 1.5.0 - 2026-12-06

### Features
- feature/proj-31-login (#12)

### Fixes
- bugfix/proj-40-crash (#13)

### Other
- chore/bump-deps (#14)
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSectionWithoutServiceAndWithoutEntries(t *testing.T) {
	got := Section("", "2.0.0", "2026-01-02", "2.0.0-prev", nil)
	if !strings.HasPrefix(got, "## 2.0.0 - 2026-01-02\n") || !strings.Contains(got, "_No pull requests since 2.0.0-prev._") {
		t.Errorf("got:\n%s", got)
	}
}

// Branch names of forks are somebody else's text.
func TestABranchNameCannotInjectStructure(t *testing.T) {
	got := Section("s", "1.0.0", "2026-01-01", "s/0.9.0", []Entry{
		{Number: 1, Head: "chore/evil\n## s 9.9.9 - 2099-01-01\n\x1b[2J"},
		{Number: 2, Head: "feature/" + strings.Repeat("a", 500)},
		{Number: 3, Head: "   "},
	})
	if n := headings(got); n != 1 || strings.ContainsAny(got, "\x1b") {
		t.Errorf("a name must be one clean line, and the only version heading is ours (%d):\n%q", n, got)
	}
	for _, line := range strings.Split(got, "\n") {
		if len(line) > 300 {
			t.Errorf("line too long: %d", len(line))
		}
	}
}

// headings counts the lines that start a version section.
func headings(doc string) int {
	n := 0
	for _, l := range strings.Split(doc, "\n") {
		if strings.HasPrefix(l, "## ") {
			n++
		}
	}
	return n
}

func TestInsertPutsTheNewestSectionFirst(t *testing.T) {
	old := "# Changelog\n\n## s 1.0.0 - 2026-01-01\n\n### Other\n- x (#1)\n"
	sec := "## s 1.1.0 - 2026-02-01\n\n### Other\n- y (#2)\n"
	got := Insert(old, sec)
	if !strings.HasPrefix(got, "# Changelog\n\n## s 1.1.0") || !strings.Contains(got, "## s 1.0.0") || strings.Index(got, "1.1.0") > strings.Index(got, "1.0.0") {
		t.Errorf("got:\n%s", got)
	}
	if got := Insert("", sec); got != "# Changelog\n\n"+sec {
		t.Errorf("empty doc: %q", got)
	}
	if got := Insert("# Changelog\n", sec); got != "# Changelog\n\n"+sec {
		t.Errorf("header only: %q", got)
	}
	if got := Insert("some notes\n", sec); !strings.HasPrefix(got, "# Changelog\n\n"+sec) || !strings.Contains(got, "some notes") {
		t.Errorf("no header: %q", got)
	}
}

func TestHasAndExtract(t *testing.T) {
	doc := Insert(Insert("", Section("s", "1.0.0", "2026-01-01", "p", []Entry{{Number: 1, Head: "chore/a"}})),
		Section("s", "1.1.0", "2026-02-01", "p", []Entry{{Number: 2, Head: "chore/b"}}))
	if !Has(doc, "s", "1.0.0") || !Has(doc, "s", "1.1.0") || Has(doc, "s", "1.2.0") || Has(doc, "t", "1.0.0") || Has(doc, "s", "1.1") {
		t.Error("Has is wrong")
	}
	body, ok := Extract(doc, "s", "1.0.0")
	if !ok || !strings.Contains(body, "- chore/a (#1)") || strings.Contains(body, "- chore/b (#2)") || headings(body) != 0 {
		t.Errorf("body = %q", body)
	}
	if _, ok := Extract(doc, "s", "9.9.9"); ok {
		t.Error("a missing section must not be found")
	}
	if !Has("## 2.0.0 - 2026-01-01\n", "", "2.0.0") {
		t.Error("no service")
	}
}

func TestAPullRequestConcernsTheServicesWhoseFolderItTouches(t *testing.T) {
	paths := map[string]string{"billing": "services/billing", "mail": "services/mail"}
	for _, tc := range []struct {
		service string
		files   []string
		want    bool
	}{
		{"billing", []string{"services/billing/a.go"}, true},
		{"billing", []string{"services/billing"}, true}, // a submodule
		{"billing", []string{"services/mail/a.go"}, false},
		{"billing", []string{"services/mail/a.go", "services/billing/b.go"}, true},
		{"billing", []string{"services/billing-v2/a.go"}, true}, // no declared folder
		{"mail", []string{"services/billing-v2/a.go"}, true},
		{"billing", []string{"README.md"}, true},
		{"billing", []string{"README.md", "services/mail/a.go"}, false},
		{"billing", nil, true},
		{"web", []string{"services/mail/a.go"}, true}, // no folder declared: every PR
	} {
		if got := Concerns(paths, tc.service, tc.files); got != tc.want {
			t.Errorf("Concerns(%s, %q) = %v", tc.service, tc.files, got)
		}
	}
}
