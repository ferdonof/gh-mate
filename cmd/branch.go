package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gh-mate/internal/gitops"
	"gh-mate/internal/model"
	"gh-mate/internal/tty"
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

// dropTypedAhead forgets the keys pressed before a question is asked: a double
// tap on an earlier screen must not answer it.
func dropTypedAhead(in io.Reader) error {
	// The dashboard hands its commands the terminal through a byteReader.
	if b, wrapped := in.(byteReader); wrapped {
		in = b.r
	}
	f, ok := in.(*os.File)
	if !ok {
		return nil
	}
	if err := tty.Flush(f); err != nil {
		return fmt.Errorf("cannot ask safely, nothing was changed: %w", err)
	}
	return nil
}

// confirm asks before something that cannot be undone. Without a terminal the
// answer has to be given with --yes.
func confirm(c *cobra.Command, d Deps, yes bool, question string) error {
	return confirmTo(c.OutOrStdout(), d, yes, question)
}

// confirmTo asks the question on w: stderr when stdout is kept for a document.
func confirmTo(w io.Writer, d Deps, yes bool, question string) error {
	if yes {
		return nil
	}
	if !d.Interactive {
		return errors.New("not running in a terminal: pass --yes to confirm")
	}
	if err := dropTypedAhead(d.In); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s [y/N] ", question)
	answer, _ := bufio.NewReader(d.In).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return errors.New("not confirmed; nothing was changed")
	}
	return nil
}

// refuseIfHeldElsewhere stops a command that must switch to branch when another
// worktree has it checked out, saying where, before anything is written. The path
// comes from git, so it is cleaned before it reaches the terminal.
func refuseIfHeldElsewhere(r gitops.Repo, branch, why string) error {
	held, err := heldNote(r, branch)
	if err != nil || held == "" {
		return err
	}
	return fmt.Errorf("%s is %s, so this clone cannot %s; nothing was changed", branch, held, why)
}

// heldNote says where another worktree has the branch, or is "" when none does.
func heldNote(r gitops.Repo, branch string) (string, error) {
	path, err := r.HeldBy(branch)
	if err != nil || path == "" {
		return "", err
	}
	return fmt.Sprintf("checked out in another worktree (%s)", Sanitize(path)), nil
}
