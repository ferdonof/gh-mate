package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// The hook runs with no network and no registered account.
func TestCommitMsg(t *testing.T) {
	const convention = "[commits]\n    convention = conventional\n"
	for _, tt := range []struct {
		name, config, branch, message string
		fails                         bool
	}{
		{"free repository, any message", "", "feature/x", "whatever", false},
		{"conventional message", convention, "feature/x", "test: x\n", false},
		{"unconventional message", convention, "feature/x", "whatever\n", true},
		{"direct commit on develop", "", "develop", "feat: x\n", true},
		{"direct commit on main", convention, "main", "feat: x\n", true},
		{"a merge is a direct commit too", convention, "develop", "Merge branch 'feature/x'\n", true},
		// A branch that does not track .gh-flow cannot say that master is the main one.
		{"direct commit on an undeclared master", "", "master", "feat: x\n", true},
		{"unreadable configuration", "[commits\n", "feature/x", "feat: x\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newStartEnv(t)
			gitIn(t, e.dir, "switch", "-q", "-C", tt.branch)
			if err := os.WriteFile(filepath.Join(e.dir, ".gh-flow"), []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			msg := filepath.Join(t.TempDir(), "COMMIT_EDITMSG")
			if err := os.WriteFile(msg, []byte(tt.message), 0o600); err != nil {
				t.Fatal(err)
			}
			err := e.run(false, "", "commit-msg", msg)
			if (err != nil) != tt.fails {
				t.Errorf("error = %v, want failure %v", err, tt.fails)
			}
		})
	}
}
