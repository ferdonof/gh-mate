package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const rev = "0123456789012345678901234567890123456789"

// setupEnv is a clone whose origin has main and no develop yet.
func setupEnv(t *testing.T) *startEnv {
	e := newStartEnv(t)
	gitIn(t, e.bare, "symbolic-ref", "HEAD", "refs/heads/main")
	gitIn(t, e.bare, "branch", "-D", "develop")
	gitIn(t, e.dir, "switch", "-q", "main")
	e.revision = rev
	e.pages[ownPage] = `{"visibility":"private"}`
	return e
}

// The repository of the clone and the one that holds the action.
const (
	ownPage    = "repos/acme/gh-mate"
	actionPage = "repos/ferdonof/gh-mate"
)

const hotfixNote = "until then a hotfix pull request into main is not checked"

func read(t *testing.T, e *startEnv, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, path)) // #nosec G304 -- test file
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const (
	hookFile     = ".git/hooks/commit-msg"
	workflowFile = ".github/workflows/gitflow.yml"
)

func TestInitWithoutATerminalOrFlagsSetsNothingUp(t *testing.T) {
	e := setupEnv(t)
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Fatal(err)
	}
	if e.remoteHas(t, "develop") || read(t, e, hookFile)+read(t, e, workflowFile)+read(t, e, ".gh-mate") != "" {
		t.Error("nothing may be written without being asked")
	}
	for _, flag := range []string{"--develop", "--hook", "--conventional", "--ci"} {
		if !strings.Contains(e.out.String(), flag) {
			t.Errorf("must suggest %s: %s", flag, e.out)
		}
	}
}

func TestInitFlagsSetEverythingUp(t *testing.T) {
	e := setupEnv(t)
	if err := e.run(false, "", "init", "--login", "alice", "--develop", "--hook", "--conventional", "--ci"); err != nil {
		t.Fatal(err)
	}
	if gitIn(t, e.bare, "rev-parse", "develop") != gitIn(t, e.bare, "rev-parse", "main") {
		t.Error("develop must be created from main")
	}
	if got := read(t, e, hookFile); got != "#!/bin/sh\nexec gh mate commit-msg \"$1\"\n" {
		t.Errorf("hook = %q", got)
	}
	info, err := os.Stat(filepath.Join(e.dir, hookFile))
	if err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("the hook must be executable: %v", err)
	}
	if !strings.Contains(read(t, e, ".gh-mate"), "convention = conventional") {
		t.Errorf(".gh-mate = %q", read(t, e, ".gh-mate"))
	}
	if !strings.Contains(read(t, e, workflowFile), "uses: ferdonof/gh-mate@"+rev+"\n") {
		t.Errorf("workflow = %q", read(t, e, workflowFile))
	}
}

func TestInitAsksForEachStepInATerminal(t *testing.T) {
	e := setupEnv(t)
	if err := e.run(true, "y\ny\nn\ny\nn\n", "init"); err != nil {
		t.Fatal(err)
	}
	// register yes, develop yes, hook no, convention yes, CI no
	if !e.remoteHas(t, "develop") || read(t, e, hookFile) != "" || read(t, e, ".gh-mate") == "" || read(t, e, workflowFile) != "" {
		t.Errorf("each answer must be honoured: %s", e.out)
	}
}

func TestInitNeverMovesAnExistingDevelop(t *testing.T) {
	e := newStartEnv(t)
	before := gitIn(t, e.bare, "rev-parse", "develop")
	gitIn(t, e.dir, "switch", "-q", "main")
	gitIn(t, e.dir, "commit", "-q", "--allow-empty", "-m", "ahead")
	gitIn(t, e.dir, "push", "-q", "origin", "main")
	if err := e.run(false, "", "init", "--login", "alice", "--develop"); err != nil {
		t.Fatal(err)
	}
	if gitIn(t, e.bare, "rev-parse", "develop") != before {
		t.Error("develop was moved")
	}
}

func TestInitNeverOverwrites(t *testing.T) {
	e := setupEnv(t)
	for path, content := range map[string]string{hookFile: "mine", workflowFile: "mine too", ".gh-mate": "[services]\n\tlist = billing\n"} {
		full := filepath.Join(e.dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.run(false, "", "init", "--login", "alice", "--hook", "--ci", "--conventional"); err != nil {
		t.Fatal(err)
	}
	if read(t, e, hookFile) != "mine" || read(t, e, workflowFile) != "mine too" {
		t.Error("an existing hook or workflow was replaced")
	}
	if got := read(t, e, ".gh-mate"); !strings.Contains(got, "list = billing") || !strings.Contains(got, "conventional") {
		t.Errorf(".gh-mate must keep what it had: %q", got)
	}
}

// A configured hooks directory may be shared by every repository of the user.
func TestInitLeavesAConfiguredHooksPathAlone(t *testing.T) {
	e := setupEnv(t)
	shared := t.TempDir()
	gitIn(t, e.dir, "config", "core.hooksPath", shared)
	if err := e.run(false, "", "init", "--login", "alice", "--hook"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(shared); len(entries) != 0 || read(t, e, hookFile) != "" {
		t.Error("no hook may be written")
	}
	if !strings.Contains(e.out.String(), "gh mate commit-msg") {
		t.Errorf("must say what to add: %s", e.out)
	}
}

func TestInitNeverWritesThroughASymlink(t *testing.T) {
	for _, link := range []string{".github", ".gh-mate"} {
		t.Run(link, func(t *testing.T) {
			e := setupEnv(t)
			outside := t.TempDir()
			target := outside
			if link == ".gh-mate" {
				target = filepath.Join(outside, "victim")
			}
			if err := os.Symlink(target, filepath.Join(e.dir, link)); err != nil {
				t.Fatal(err)
			}
			if err := e.run(false, "", "init", "--login", "alice", "--ci", "--conventional"); err == nil {
				t.Error("expected an error")
			}
			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Errorf("wrote outside the clone: %v", entries)
			}
		})
	}
}

// A build that does not know its own commit cannot pin the action.
func TestInitDoesNotWriteAnUnpinnedWorkflow(t *testing.T) {
	e := setupEnv(t)
	e.revision = ""
	if err := e.run(false, "", "init", "--login", "alice", "--ci"); err == nil {
		t.Error("an explicit --ci that cannot be done is an error")
	}
	if read(t, e, workflowFile) != "" {
		t.Error("no workflow without a pinned commit")
	}
}

func TestInitDeclaresAMasterMainBranch(t *testing.T) {
	e := setupEnv(t)
	gitIn(t, e.bare, "branch", "-m", "main", "master")
	gitIn(t, e.bare, "symbolic-ref", "HEAD", "refs/heads/master")
	gitIn(t, e.dir, "fetch", "-q", "--prune", "origin")
	e.out = &bytes.Buffer{}
	if err := e.run(false, "", "init", "--login", "alice", "--develop"); err != nil {
		t.Fatal(err)
	}
	if !e.remoteHas(t, "develop") || !strings.Contains(read(t, e, ".gh-mate"), "main = master") {
		t.Errorf("develop from master, declared in .gh-mate: %q", read(t, e, ".gh-mate"))
	}
}

// Declining everything writes nothing, not even the name of a master branch.
func TestInitWritesNothingWhenEveryStepIsDeclined(t *testing.T) {
	e := setupEnv(t)
	gitIn(t, e.bare, "branch", "-m", "main", "master")
	gitIn(t, e.bare, "symbolic-ref", "HEAD", "refs/heads/master")
	gitIn(t, e.dir, "fetch", "-q", "--prune", "origin")
	if err := e.run(true, "y\nn\nn\nn\nn\n", "init"); err != nil {
		t.Fatal(err)
	}
	if read(t, e, ".gh-mate") != "" || e.remoteHas(t, "develop") {
		t.Errorf("nothing was accepted: %q", read(t, e, ".gh-mate"))
	}
	if !strings.Contains(e.out.String(), "main = master") {
		t.Errorf("must say what .gh-mate needs: %s", e.out)
	}
}

// The hook reads .gh-mate to know the main branch: without it, master would be
// left unprotected.
func TestInitHookDeclaresAMasterMainBranch(t *testing.T) {
	e := newStartEnv(t)
	gitIn(t, e.bare, "branch", "-m", "main", "master")
	gitIn(t, e.dir, "fetch", "-q", "--prune", "origin")
	if err := e.run(false, "", "init", "--login", "alice", "--hook"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, e, ".gh-mate"), "main = master") {
		t.Errorf(".gh-mate = %q", read(t, e, ".gh-mate"))
	}
}

// Asking for what is already there must say so, as the hook, the workflow and
// the protection do, instead of printing nothing.
func TestInitSaysWhenConventionalCommitsWereAlreadyRequired(t *testing.T) {
	e := setupEnv(t)
	if err := e.run(false, "", "init", "--login", "alice", "--conventional"); err != nil {
		t.Fatal(err)
	}
	e.out.Reset()
	if err := e.run(false, "", "init", "--login", "alice", "--conventional"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), ".gh-mate already requires Conventional Commits; it was left as it is") {
		t.Errorf("init says nothing: %q", e.out.String())
	}
}

// A public repository cannot use a private action: the check would fail on
// every pull request.
func TestInitCIOnAPublicRepositoryNeedsAPublicAction(t *testing.T) {
	for name, tc := range map[string]struct {
		action  string
		written bool
	}{
		"the action is hidden from this user": {"HTTP 404", false},
		"the action is private":               {`{"visibility":"private"}`, false},
		"the action is public":                {`{"visibility":"public"}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupEnv(t)
			e.pages[ownPage] = `{"visibility":"public"}`
			e.pages[actionPage] = tc.action
			if err := e.run(false, "", "init", "--login", "alice", "--ci", "--conventional"); err != nil {
				t.Fatal(err)
			}
			if got := read(t, e, workflowFile) != ""; got != tc.written {
				t.Errorf("workflow written = %v: %s", got, e.out)
			}
			if refused := strings.Contains(e.out.String(), "CI check was not added"); refused == tc.written {
				t.Errorf("the user must be told exactly when it is not added: %s", e.out)
			}
			if got := strings.Contains(e.out.String(), hotfixNote); got != tc.written {
				t.Errorf("the hotfix note goes with a written workflow only: %s", e.out)
			}
			if read(t, e, ".gh-mate") == "" {
				t.Error("the other steps must still run")
			}
		})
	}
}

func TestInitDoesNotOfferACheckThatCannotRun(t *testing.T) {
	e := setupEnv(t)
	e.pages[ownPage] = `{"visibility":"public"}`
	e.pages[actionPage] = "HTTP 404"
	if err := e.run(true, "y\nn\nn\nn\nn\n", "init"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.out.String(), "Add the CI check") {
		t.Errorf("a check that would always fail must not be offered: %s", e.out)
	}
}

func TestInitStopsWhenTheVisibilityCannotBeRead(t *testing.T) {
	for name, page := range map[string]string{ownPage: "HTTP 500", actionPage: "HTTP 500"} {
		t.Run(name, func(t *testing.T) {
			e := setupEnv(t)
			e.pages[ownPage] = `{"visibility":"public"}`
			e.pages[name] = page
			if err := e.run(false, "", "init", "--login", "alice", "--ci"); err == nil {
				t.Error("an unreadable visibility must not count as an answer")
			}
			if read(t, e, workflowFile) != "" {
				t.Error("no workflow without knowing it can run")
			}
		})
	}
}

func TestInitSaysWhenMainGetsTheCheck(t *testing.T) {
	e := setupEnv(t)
	if err := e.run(false, "", "init", "--login", "alice", "--ci"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), hotfixNote) {
		t.Errorf("the gap until the first release must be said: %s", e.out)
	}
}
