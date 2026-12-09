package cmd

import (
	"strings"
	"testing"
)

// The reference is read from the command tree, so a flag added to a command
// shows up without anybody remembering to document it twice.
func TestCommandsListsEveryActionWithItsParameters(t *testing.T) {
	e := newStartEnv(t)
	e.active = "" // no registered account is needed to read the reference
	if err := e.run(false, "", "commands"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	for _, w := range []string{"start", "finish", "update", "tag", "ready", "abort", "cleanup", "status", "check", "init", "dashboard",
		"--dry-run", "--auto", "--pr <int>", "--rebase", "--title <string>", "show what would be done and change nothing"} {
		if !strings.Contains(out, w) {
			t.Errorf("the reference lacks %q:\n%s", w, out)
		}
	}
}

func TestCommandsOfOneActionShowsOnlyThatOne(t *testing.T) {
	e := newStartEnv(t)
	if err := e.run(false, "", "commands", "update"); err != nil {
		t.Fatal(err)
	}
	out := e.out.String()
	if !strings.Contains(out, "gh mate update [--rebase|--merge] [--dry-run]") || !strings.Contains(out, "--rebase") || strings.Contains(out, "--auto") {
		t.Errorf("output = %q", out)
	}
	if err := e.run(false, "", "commands", "nope"); err == nil || !strings.Contains(err.Error(), `no action called "nope"`) {
		t.Errorf("err = %v", err)
	}
}
