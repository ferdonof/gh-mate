package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gh-mate/internal/gitops"
	"gh-mate/internal/plan"
)

// An untracked CHANGELOG.md is the user's only copy: it is neither committed
// for them nor removed when something fails.
func TestAnUntrackedChangelogIsLeftAlone(t *testing.T) {
	e := newStartEnv(t)
	path := filepath.Join(e.dir, "CHANGELOG.md")
	if err := os.WriteFile(path, []byte("my notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, added, err := commitChangelog(gitops.Repo{Dir: e.dir}, plan.Plan{Branch: "develop"}, nil, func() (string, error) { return "## 1.0.0\n", nil })
	if added || err == nil || !strings.Contains(err.Error(), "not tracked") {
		t.Errorf("added=%v err=%v", added, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "my notes\n" {
		t.Errorf("the file changed: %q", got)
	}
}
