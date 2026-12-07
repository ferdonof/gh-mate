package commitmsg

import "testing"

func TestValid(t *testing.T) {
	for subject, want := range map[string]bool{
		"feat: add login":             true,
		"fix(auth)!: drop old tokens": true,
		"docs(api/v2): explain":       true,
		"test: x":                     true,
		"Merge branch 'develop'":      true,
		`Revert "feat: add login"`:    true,
		`Reapply "feat: add login"`:   true,
		"fixup! feat: add login":      true,
		"squash! feat: add login":     true,
		"amend! feat: add login":      true,
		"Add login":                   false,
		"feat:add login":              false,
		"feat: ":                      false,
		"Feat: add login":             false,
		"wip: add login":              false,
		"feat(): add login":           false,
		"":                            false,
	} {
		if got := Valid(subject); got != want {
			t.Errorf("Valid(%q) = %v, want %v", subject, got, want)
		}
	}
}

func TestType(t *testing.T) {
	if k, ok := Type("fix(a)!: b"); !ok || k != "fix" {
		t.Errorf("got %q %v", k, ok)
	}
	if _, ok := Type("Merge x"); ok {
		t.Error("a merge subject has no type")
	}
}

func TestSubjectSkipsCommentsAndBlankLines(t *testing.T) {
	if got := Subject([]byte("\n# comment\r\n  \nfeat: x\r\nbody\n")); got != "feat: x" {
		t.Errorf("got %q", got)
	}
}
