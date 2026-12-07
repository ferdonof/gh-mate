package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gh-flow/internal/commitmsg"
	"gh-flow/internal/config"
	"gh-flow/internal/gitops"
	"gh-flow/internal/model"
)

func newCommitMsg(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "commit-msg <message file>",
		Short: "Check a commit before git records it (for the commit-msg hook)",
		Long: "Meant to be run by git's commit-msg hook. It refuses a commit made directly on the main branch or on develop, " +
			"and, when .gh-flow declares commits.convention = conventional, a subject that is not type(scope)!: description. " +
			"Subjects git writes itself (Merge, Revert, fixup!, squash!, amend!) pass.\n\n" +
			"It reads only the clone: no network and no registered account.",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{skipAccount: "true"},
		RunE: func(_ *cobra.Command, args []string) error {
			message, err := os.ReadFile(args[0]) // #nosec G304 -- the message file git hands to the hook, only read
			if err != nil {
				return err
			}
			cfg, err := config.Load(filepath.Join(d.Dir, ".gh-flow"))
			if err != nil {
				return err
			}
			branch, err := (gitops.Repo{Dir: d.Dir}).Current()
			if err != nil {
				return err
			}
			subject := commitmsg.Subject(message)
			if (branch == cfg.Main || branch == model.Develop) && !strings.HasPrefix(subject, "Merge ") {
				return fmt.Errorf("no direct commits on %s: start a branch with gh flow start", branch)
			}
			if cfg.Convention != "" && !commitmsg.Valid(subject) {
				return fmt.Errorf("the commit subject %q is not type(scope)!: description, with type one of %s", subject, commitmsg.Types)
			}
			return nil
		},
	}
}
