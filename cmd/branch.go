package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gh-flow/internal/gitops"
	"gh-flow/internal/model"
)

// workBranch is the checked-out branch, when it is one of the user's own: update
// and abort rewrite or delete it, so a shared branch is never one.
func workBranch(dir string) (string, model.Parsed, error) {
	op, err := (gitops.Repo{Dir: dir}).InProgress()
	if err != nil {
		return "", model.Parsed{}, err
	}
	if op != "" {
		return "", model.Parsed{}, fmt.Errorf("a %s is in progress; finish it or abort it first", op)
	}
	branch, err := currentBranch(dir)
	if err != nil {
		return "", model.Parsed{}, err
	}
	parsed, err := model.Parse(branch)
	if err != nil {
		return "", model.Parsed{}, fmt.Errorf("%w (branches are named <type>/<name>)", err)
	}
	if parsed.Kind == model.Develop || parsed.Def.Base == "" {
		return "", model.Parsed{}, fmt.Errorf("%s is not a branch of yours to change; switch to a feature, bugfix, chore, release or hotfix branch", branch)
	}
	return branch, parsed, nil
}

// confirm asks before something that cannot be undone. Without a terminal the
// answer has to be given with --yes.
func confirm(c *cobra.Command, d Deps, yes bool, question string) error {
	if yes {
		return nil
	}
	if !d.Interactive {
		return errors.New("not running in a terminal: pass --yes to confirm")
	}
	fmt.Fprintf(c.OutOrStdout(), "%s [y/N] ", question)
	answer, _ := bufio.NewReader(d.In).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return errors.New("not confirmed; nothing was changed")
	}
	return nil
}
