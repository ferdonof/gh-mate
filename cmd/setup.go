package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"

	"gh-mate/internal/config"
	"gh-mate/internal/ghapi"
	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
)

const (
	configFile   = ".gh-mate"
	workflowPath = ".github/workflows/gitflow.yml"
	commitHook   = "#!/bin/sh\nexec gh mate commit-msg \"$1\"\n"
	actionRepo   = "ferdonof/gh-mate"
)

// workflow runs gh mate check on every pull request. The action is pinned to a
// full commit, so a new rule reaches the repository only through a reviewed PR.
const workflow = `name: gitflow
on:
  pull_request:
    types: [opened, edited, reopened, synchronize, labeled, unlabeled, ready_for_review]

permissions:
  contents: read
  pull-requests: read

jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: ` + actionRepo + `@%s
`

// workflowBefore is everything the written workflow holds before the commit.
var workflowBefore, _, _ = strings.Cut(workflow, "%s")

var revisionPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// buildRevision is the commit this binary was built from, or "" when it is not
// known exactly (no version control stamp, or built from a modified tree).
func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if settings["vcs.modified"] != "false" {
		return ""
	}
	return settings["vcs.revision"]
}

// setup is what the user asked init to set up besides the registration. A step
// is done when its flag is given or the user says yes in a terminal.
type setup struct{ develop, hook, conventional, ci, protect bool }

type installer struct {
	d    Deps
	out  io.Writer
	in   *bufio.Reader
	repo gitops.Repo // at the top of the clone
	api  *ghapi.Client
}

func (i installer) wants(flag bool, question string) bool {
	if flag {
		return true
	}
	if !i.d.Interactive {
		return false
	}
	if err := dropTypedAhead(i.d.In); err != nil {
		fmt.Fprintf(i.out, "%s: %s\n", question, SanitizeError(err.Error()))
		return false
	}
	fmt.Fprintf(i.out, "%s [y/N] ", question)
	answer, _ := i.in.ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

func (i installer) run(s setup) error {
	if !i.d.Interactive && s == (setup{}) {
		fmt.Fprintln(i.out, "Optional setup, run init again with: --develop (create develop), --hook (commit-msg hook), --conventional (Conventional Commits), --ci (CI check), --protect (branch protection)")
		return nil
	}
	top, err := i.repo.Root()
	if err != nil {
		return err
	}
	i.repo = gitops.Repo{Dir: top}
	cfg, err := config.Load(filepath.Join(top, configFile))
	if err != nil {
		return err
	}
	main := i.mainBranch(cfg.Main)
	wrote := false

	created, err := i.createDevelop(s.develop, main)
	if err != nil {
		return err
	}
	hooked, err := i.installHook(s.hook)
	if err != nil {
		return err
	}
	if cfg.Convention == "" && i.wants(s.conventional, "Require Conventional Commits in this repository (writes "+configFile+")?") {
		if err := i.setConfig(top, "commits.convention", "conventional"); err != nil {
			return err
		}
		fmt.Fprintf(i.out, "%s declares Conventional Commits\n", configFile)
		wrote = true
	} else if cfg.Convention != "" && s.conventional {
		fmt.Fprintf(i.out, "%s already requires Conventional Commits; it was left as it is\n", configFile)
	}
	added, err := i.addWorkflow(top, s.ci)
	if err != nil {
		return err
	}
	wrote = wrote || added
	if added && main != "" {
		fmt.Fprintf(i.out, "%s gets the check only once a release brings the workflow to it: until then a hotfix pull request into %s is not checked\n", main, main)
	}

	// The default is "main": any other name must be declared, or no command
	// would find the branch.
	if main != "" && main != cfg.Main {
		if created || hooked || wrote || s.protect {
			if err := i.setConfig(top, "mate.main", main); err != nil {
				return err
			}
			wrote = true
		} else {
			fmt.Fprintf(i.out, "The main branch is %s: declare it in %s under [mate] as main = %s\n", main, configFile, main)
		}
	}
	if wrote {
		fmt.Fprintln(i.out, "Commit what was written through a pull request, starting with: git switch -c chore/gitflow-setup")
	}
	return i.protect(s.protect, main)
}

// mainBranch is the main branch of origin as the clone last saw it: the
// configured one, or master when nothing else was configured. "" when neither
// is there.
func (i installer) mainBranch(configured string) string {
	names := []string{configured}
	if configured == model.Main {
		names = append(names, "master")
	}
	for _, name := range names {
		if _, err := i.repo.RemoteTip(name); err == nil {
			return name
		}
	}
	return ""
}

// createDevelop reports whether it created the branch.
func (i installer) createDevelop(flag bool, main string) (bool, error) {
	if main == "" {
		if flag {
			return false, errors.New("origin has no main or master branch in this clone to create develop from; push one and run git fetch")
		}
		return false, nil
	}
	exists, err := i.repo.RemoteExists(model.Develop)
	if err != nil {
		return false, err
	}
	if exists {
		fmt.Fprintln(i.out, "origin already has develop; it was left as it is")
		return false, nil
	}
	if !i.wants(flag, "origin has no develop. Create it from "+main+" and push it?") {
		return false, nil
	}
	if err := i.repo.CreateRemote(model.Develop, main); err != nil {
		return false, err
	}
	fmt.Fprintf(i.out, "develop created from %s on origin\n", main)
	return true, nil
}

// installHook writes the commit-msg hook of this clone. It never replaces one,
// and never writes into a configured hooks path, which other repositories may
// share. It reports whether the user asked for the hook.
func (i installer) installHook(flag bool) (bool, error) {
	if !i.wants(flag, "Install the commit-msg hook (refuses direct commits on main and develop, applies the commit convention)?") {
		return false, nil
	}
	dir, configured, err := i.repo.HooksDir()
	if err != nil {
		return false, err
	}
	byHand := "add this line to your commit-msg hook yourself: gh mate commit-msg \"$1\""
	if configured {
		fmt.Fprintln(i.out, "core.hooksPath is set, so no hook was written; "+byHand)
		return true, nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return false, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	created, err := createNew(root, "commit-msg", commitHook, 0o755)
	if err != nil {
		return false, err
	}
	if !created {
		fmt.Fprintln(i.out, "A commit-msg hook already exists and was not touched; "+byHand)
		return true, nil
	}
	fmt.Fprintln(i.out, "commit-msg hook installed in this clone")
	return true, nil
}

// setConfig sets one key of .gh-mate, keeping the rest. The clone is not
// trusted: a symlink would send the write outside it.
func (i installer) setConfig(top, key, value string) error {
	path := filepath.Join(top, configFile)
	info, err := os.Lstat(path)
	switch {
	case err == nil && !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file (a symlink?); gh mate will not write through it", configFile)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}
	return i.repo.SetFileConfig(configFile, key, value)
}

func (i installer) addWorkflow(top string, flag bool) (bool, error) {
	revision := ""
	if i.d.Revision != nil {
		revision = i.d.Revision()
	}
	if !revisionPattern.MatchString(revision) {
		msg := "this build of gh mate does not know its own commit, so it cannot pin the action; add the workflow by hand (see the README)"
		if flag {
			return false, errors.New(msg)
		}
		if i.d.Interactive {
			fmt.Fprintln(i.out, "CI check: "+msg)
		}
		return false, nil
	}
	// A Root refuses any path that leaves the clone through a symlink.
	root, err := os.OpenRoot(top)
	if err != nil {
		return false, err
	}
	defer root.Close()
	// A check that cannot run fails every pull request, so it is not offered. A
	// workflow that is already there is the user's: nothing is asked about it.
	if _, err := root.Lstat(workflowPath); errors.Is(err, os.ErrNotExist) && (flag || i.d.Interactive) {
		usable, err := i.api.CanUseAction(actionRepo)
		if err != nil {
			return false, err
		}
		if !usable {
			fmt.Fprintf(i.out, "CI check was not added: this repository is public and %s is not, so the check would fail on every pull request\n", actionRepo)
			return false, nil
		}
	}
	if !i.wants(flag, "Add the CI check that validates each pull request (writes "+workflowPath+")?") {
		return false, nil
	}
	if err := root.MkdirAll(filepath.Dir(workflowPath), 0o755); err != nil {
		return false, err
	}
	created, err := createNew(root, workflowPath, fmt.Sprintf(workflow, revision), 0o644)
	if err != nil {
		return false, err
	}
	if !created {
		fmt.Fprintf(i.out, "%s already exists and was not touched\n", workflowPath)
		return false, nil
	}
	fmt.Fprintf(i.out, "%s written. While gh-mate is private, a private repository can use its action only once allowed in gh-mate's Settings > Actions > General > Access\n", workflowPath)
	return true, nil
}

// protect asks GitHub to enforce the model on the shared branches. A rule that
// exists is left alone, and where GitHub refuses, the user is told that nothing
// enforces anything.
func (i installer) protect(flag bool, main string) error {
	if main == "" {
		if flag {
			return errors.New("origin has no main or master branch in this clone to protect")
		}
		return nil
	}
	if !i.wants(flag, "Protect "+main+" and develop on GitHub (pull request required, administrators included)?") {
		return nil
	}
	refused := func(branch string) {
		fmt.Fprintf(i.out, "%s was not protected: GitHub refused (a private repository needs a paid plan, and you need admin rights), so the Gitflow rules are advisory only there\n", branch)
	}
	for _, branch := range []string{main, model.Develop} {
		exists, err := i.repo.RemoteExists(branch)
		if err != nil {
			return err
		}
		if !exists {
			fmt.Fprintf(i.out, "origin has no %s, so it was not protected\n", branch)
			continue
		}
		protected, err := i.api.Protected(branch)
		if errors.Is(err, ghapi.ErrProtectionUnavailable) {
			refused(branch)
			continue
		}
		if err != nil {
			return err
		}
		if protected {
			fmt.Fprintf(i.out, "%s is already protected; its rule was left as it is\n", branch)
			continue
		}
		check, missing, err := i.requirableCheck(branch)
		if err != nil {
			return err
		}
		err = i.api.Protect(branch, check)
		if errors.Is(err, ghapi.ErrProtectionUnavailable) {
			refused(branch)
			continue
		}
		if err != nil {
			return err
		}
		if check == "" {
			fmt.Fprintf(i.out, "%s is protected without the check, because %s; once it %s, add the check \"check\" to its rule\n", branch, missing.reason, missing.until)
			continue
		}
		fmt.Fprintf(i.out, "%s is protected: pull request and check required\n", branch)
	}
	return nil
}

// gap is why the check cannot be required yet, and how the sentence "once it
// ..." ends for it.
type gap struct{ reason, until string }

// requirableCheck is the check to require on the branch, or "" and the gap.
// A required check that never reports blocks every pull request, so two things
// must hold: the branch carries the workflow exactly as gh mate writes it, and
// that workflow has already passed here. The file alone does not prove it can
// run: a private action does not resolve from a public repository.
func (i installer) requirableCheck(branch string) (check string, missing gap, err error) {
	data, found, err := i.api.File(workflowPath, branch)
	if err != nil {
		return "", gap{}, err
	}
	rest, ok := strings.CutPrefix(string(data), workflowBefore)
	if !found || !ok || !revisionPattern.MatchString(strings.TrimSuffix(rest, "\n")) {
		return "", gap{"the CI workflow is not on it yet", "is there and has passed"}, nil
	}
	passed, err := i.api.Passed(path.Base(workflowPath))
	if err != nil {
		return "", gap{}, err
	}
	if !passed {
		return "", gap{"the CI workflow has never passed in this repository", "has"}, nil
	}
	return "check", gap{}, nil
}

// createNew writes a file only if nothing has that name.
func createNew(root *os.Root, name, content string, mode os.FileMode) (bool, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return false, err
	}
	return true, f.Close()
}
