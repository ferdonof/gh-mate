// Package cmd wires the gh mate subcommands.
package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gh-mate/internal/account"
	"gh-mate/internal/dashboard"
	"gh-mate/internal/ghapi"
)

// Deps are the outside-world dependencies of the commands, injected so tests
// can replace them.
type Deps struct {
	Dir         string                                   // repository directory; "" means the current one
	Connect     func(host string) (Conn, error)          // the account gh would use on host, and the client that proved it
	Origin      func(dir string) (account.Remote, error) // the repository origin points to; account.Origin when nil
	Now         func() time.Time                         // the clock; time.Now when nil
	Interactive bool                                     // stdin and stdout are a terminal
	In          io.Reader

	Getenv       func(key string) string                // the environment; empty when nil
	ConnectToken func(host, token string) (Conn, error) // a client for a token given by CI
	Revision     func() string                          // the commit gh mate was built from; "" when unknown

	// Sleep pauses between two reads of finish --auto; a timer when nil.
	Sleep func(context.Context, time.Duration) error
	// Screen shows the dashboard until the user chooses; dashboard.Run when nil.
	Screen func(context.Context, dashboard.Model) (dashboard.Model, error)
}

// Conn is a verified connection: the login and the very client that proved it.
// Commands must use this client, so the account that was checked is the
// account that does the work.
type Conn struct {
	Login   string
	REST    ghapi.REST
	GraphQL ghapi.GraphQL
}

func connectDefault(host string) (Conn, error) {
	login, client, gql, err := account.Connect(host)
	if err != nil {
		return Conn{}, err
	}
	return Conn{Login: login, REST: client, GraphQL: gql}, nil
}

func connectTokenDefault(host, token string) (Conn, error) {
	client, gql, err := account.ConnectRunner(host, token)
	if err != nil {
		return Conn{}, err
	}
	return Conn{REST: client, GraphQL: gql}, nil
}

type restKey struct{}
type gqlKey struct{}

func graphQLFrom(ctx context.Context) (ghapi.GraphQL, bool) {
	g, ok := ctx.Value(gqlKey{}).(ghapi.GraphQL)
	return g, ok
}

func restFrom(ctx context.Context) (ghapi.REST, bool) {
	r, ok := ctx.Value(restKey{}).(ghapi.REST)
	return r, ok
}

// DefaultDeps are the real dependencies.
func DefaultDeps() Deps {
	return Deps{
		Dir:         ".",
		Connect:     connectDefault,
		Interactive: isTerminal(os.Stdin) && isTerminal(os.Stdout),
		In:          os.Stdin,

		Getenv:       os.Getenv,
		ConnectToken: connectTokenDefault,
		Revision:     buildRevision,
	}
}

// isTerminal reports whether f is a real terminal. A character device such as
// /dev/null is not one.
func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// skipAccount marks the commands that run without a registered account.
const skipAccount = "gh-mate/skip-account"

// NewRoot builds the root command, `gh mate`.
func NewRoot(d Deps) *cobra.Command {
	if d.Dir == "" {
		d.Dir = "."
	}
	if d.Origin == nil {
		d.Origin = account.Origin
	}
	if d.Getenv == nil {
		d.Getenv = func(string) string { return "" }
	}
	if d.ConnectToken == nil {
		d.ConnectToken = connectTokenDefault
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	root := &cobra.Command{
		Use:           "mate",
		Short:         "Guide developers through the Gitflow branch lifecycle",
		Long:          "gh mate guides developers through the Gitflow branch lifecycle and validates the same model in CI.\n\nEvery command except init refuses to run until the clone is registered with gh mate init, and checks on each run that the active gh account is the registered one. The exception is check inside GitHub Actions, which uses the job's token.",
		Args:          cobra.NoArgs,
		RunE:          func(c *cobra.Command, _ []string) error { return c.Help() },
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			if runsWithoutAccount(c) {
				return nil
			}
			ci := inActions(d) && c.Annotations[ciCheck] == "true"
			connect := requireAccount
			if ci {
				connect = connectRunner
			}
			b, conn, err := connect(d)
			if err != nil {
				return err
			}
			if isDryRun(c) {
				conn.REST, conn.GraphQL = readOnlyREST{conn.REST}, readOnlyGraphQL{}
			}
			ctx := account.WithBinding(c.Context(), b)
			ctx = context.WithValue(ctx, restKey{}, conn.REST)
			c.SetContext(context.WithValue(ctx, gqlKey{}, conn.GraphQL))
			who := "as " + b.Login
			if ci {
				who = "with the GitHub Actions token"
			}
			c.PrintErrf("gh mate: %s · %s · %s\n", b.Host, b.Repo, who)
			return nil
		},
	}
	root.AddCommand(newInit(d), newCheck(d), newStart(d), newTag(d), newFinish(d), newReady(d), newStatus(d), newUpdate(d), newAbort(d), newCleanup(d), newCommitMsg(d), newDashboard(d), newCommands(d))
	return root
}

func runsWithoutAccount(c *cobra.Command) bool {
	if c.Parent() == nil {
		return true // the bare root only prints help
	}
	for p := c; p != nil; p = p.Parent() {
		if p.Annotations[skipAccount] == "true" {
			return true
		}
		switch p.Name() {
		case "help", "completion", "__complete", "__completeNoDesc":
			return true
		}
	}
	return false
}

// requireAccount verifies the clone is registered and that the origin and the
// active gh account still match the registration. It returns the verified
// connection, whose client the command must keep using.
func requireAccount(d Deps) (account.Binding, Conn, error) {
	b, ok, err := account.Load(d.Dir)
	if err != nil {
		return account.Binding{}, Conn{}, err
	}
	if !ok {
		return account.Binding{}, Conn{}, account.ErrNotRegistered
	}
	remote, err := d.Origin(d.Dir)
	if err != nil {
		return account.Binding{}, Conn{}, err
	}
	conn, err := d.Connect(b.Host)
	if err != nil {
		return account.Binding{}, Conn{}, err
	}
	if err := account.Check(b, remote, conn.Login); err != nil {
		return account.Binding{}, Conn{}, err
	}
	return b, conn, nil
}

// currentBranch is the branch checked out in dir.
func currentBranch(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "branch", "--show-current").Output() // #nosec G204 -- dir is the clone path chosen by this program, argument list, no shell
	if err != nil {
		return "", errors.New("cannot read the current branch")
	}
	branch := strings.TrimSpace(string(out))
	if branch == "" {
		return "", errors.New("not on a branch (detached HEAD); pass --pr <number>")
	}
	return branch, nil
}

// Sanitize makes a message safe to print: error text can come from the API
// server, and a control character in it could rewrite the user's terminal.
func Sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == utf8.RuneError, r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0:
			b.WriteRune('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SanitizeError is Sanitize for an error message, which may span lines: git
// explains itself that way. Every line after the first is indented, so text
// from outside cannot pass for a line of gh mate's own output. A lone carriage
// return stays unprintable, because it would overwrite the line.
func SanitizeError(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\t", "    ").Replace(s)
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, line := range lines {
		lines[i] = Sanitize(line)
		if i > 0 && line != "" {
			lines[i] = "  " + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}
