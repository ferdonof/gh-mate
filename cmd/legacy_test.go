package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A repository still configured under the old name must not lose its rules
// without a word: every reader refuses it and says how to migrate.
func TestOldConfigurationFileIsRefused(t *testing.T) {
	e := newStartEnv(t)
	e.serve("chore/x")
	e.pages["repos/acme/gh-mate/contents/.gh-mate?ref=develop"] = "HTTP 404"
	e.pages["repos/acme/gh-mate/contents/.gh-flow?ref=develop"] = `{"type":"file","encoding":"base64","content":""}`
	err := e.run(false, "", "start", "chore", "x")
	if err == nil || !strings.Contains(err.Error(), "rename it to .gh-mate") {
		t.Errorf("start: err = %v", err)
	}

	if err := os.WriteFile(filepath.Join(e.dir, ".gh-flow"), []byte("[commits]\n convention = conventional\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg := filepath.Join(t.TempDir(), "msg")
	if err := os.WriteFile(msg, []byte("anything goes"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.dir, "switch", "-q", "-c", "chore/y")
	err = e.run(false, "", "commit-msg", msg)
	if err == nil || !strings.Contains(err.Error(), "rename it to .gh-mate") {
		t.Errorf("commit-msg: err = %v", err)
	}
}
