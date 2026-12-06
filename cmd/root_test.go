package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gh-flow/internal/account"
)

type env struct {
	dir    string
	active string // account the fake gh reports
	ran    bool   // the probe command ran
	out    *bytes.Buffer
	errOut *bytes.Buffer
}

func newEnv(t *testing.T, origin string) *env {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return &env{dir: dir, active: "alice", out: &bytes.Buffer{}, errOut: &bytes.Buffer{}}
}

// run executes gh flow with the fake account and a probe command that stands
// for any real command.
func (e *env) run(interactive bool, stdin string, args ...string) error {
	root := NewRoot(Deps{
		Dir: e.dir,
		Identity: func(host string) (string, error) {
			if e.active == "" {
				return "", errors.New("no gh login for " + host)
			}
			return e.active, nil
		},
		Interactive: interactive,
		In:          strings.NewReader(stdin),
	})
	root.AddCommand(&cobra.Command{Use: "probe", RunE: func(c *cobra.Command, _ []string) error {
		e.ran = true
		if _, ok := account.FromContext(c.Context()); !ok {
			return errors.New("binding missing from the context")
		}
		return nil
	}})
	e.out.Reset()
	e.errOut.Reset()
	e.ran = false
	root.SetOut(e.out)
	root.SetErr(e.errOut)
	root.SetArgs(args)
	return root.Execute()
}

func TestRootHelp(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(false, "", "--help"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "Gitflow") {
		t.Errorf("help does not mention Gitflow:\n%s", e.out)
	}
}

func TestUnknownCommandFails(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(false, "", "nope"); err == nil {
		t.Error("expected an error for an unknown command")
	}
}

func TestCommandsRefuseToRunUnregistered(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	err := e.run(false, "", "probe")
	if err == nil || !strings.Contains(err.Error(), "gh flow init") {
		t.Fatalf("err = %v", err)
	}
	if e.ran {
		t.Error("the command must not run when the clone is not registered")
	}
}

func TestHelpAndInitDoNotNeedRegistration(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(false, "", "help"); err != nil {
		t.Errorf("help: %v", err)
	}
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Errorf("init: %v", err)
	}
}

func TestInitWithLoginRegistersAndCommandsRun(t *testing.T) {
	e := newEnv(t, "git@ghe.example.com:team/repo.git")
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"ghe.example.com", "team/repo", "alice"} {
		if !strings.Contains(e.out.String(), w) {
			t.Errorf("init output missing %q:\n%s", w, e.out)
		}
	}
	b, ok, err := account.Load(e.dir)
	if err != nil || !ok || b != (account.Binding{Host: "ghe.example.com", Login: "alice", Repo: "team/repo"}) {
		t.Fatalf("binding = %+v ok=%v err=%v", b, ok, err)
	}
	if err := e.run(false, "", "probe"); err != nil || !e.ran {
		t.Fatalf("probe: ran=%v err=%v", e.ran, err)
	}
	if !strings.Contains(e.errOut.String(), "ghe.example.com") || !strings.Contains(e.errOut.String(), "alice") {
		t.Errorf("each run must print the identity line, got %q", e.errOut)
	}
}

func TestInitRejectsLoginThatIsNotTheActiveAccount(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	err := e.run(false, "", "init", "--login", "bob")
	if err == nil || !strings.Contains(err.Error(), "gh auth switch --hostname github.com --user bob") {
		t.Fatalf("err = %v", err)
	}
	if _, ok, _ := account.Load(e.dir); ok {
		t.Error("nothing must be saved")
	}
}

func TestInitNonInteractiveRequiresLogin(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	err := e.run(false, "", "init")
	if err == nil || !strings.Contains(err.Error(), "--login") {
		t.Fatalf("err = %v", err)
	}
	if _, ok, _ := account.Load(e.dir); ok {
		t.Error("nothing must be saved")
	}
}

func TestInitInteractiveAsksForConfirmation(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(true, "n\n", "init"); err == nil {
		t.Error("answering n must abort")
	}
	if _, ok, _ := account.Load(e.dir); ok {
		t.Error("nothing must be saved after n")
	}
	if err := e.run(true, "y\n", "init"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "alice") || !strings.Contains(e.out.String(), "acme/gh-flow") {
		t.Errorf("the prompt must name the account and the repository:\n%s", e.out)
	}
	if b, ok, _ := account.Load(e.dir); !ok || b.Login != "alice" {
		t.Errorf("binding = %+v ok=%v", b, ok)
	}
}

func TestInitFailsWhenNotLoggedIn(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	e.active = ""
	if err := e.run(false, "", "init", "--login", "alice"); err == nil {
		t.Error("expected an error")
	}
}

func TestSwitchingAccountBlocksCommands(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Fatal(err)
	}
	e.active = "bob"
	err := e.run(false, "", "probe")
	if err == nil || !strings.Contains(err.Error(), "gh auth switch --hostname github.com --user alice") {
		t.Fatalf("err = %v", err)
	}
	if e.ran {
		t.Error("the command must not run with the wrong account")
	}
}

func TestChangedOriginBlocksCommands(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", e.dir, "remote", "set-url", "origin", "https://github.com/other/fork.git").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	err := e.run(false, "", "probe")
	if err == nil || !strings.Contains(err.Error(), "other/fork") {
		t.Fatalf("err = %v", err)
	}
}

func TestInitCanReplaceTheRegisteredAccount(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-flow.git")
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Fatal(err)
	}
	e.active = "bob"
	if err := e.run(false, "", "init", "--login", "bob"); err != nil {
		t.Fatal(err)
	}
	if b, _, _ := account.Load(e.dir); b.Login != "bob" {
		t.Errorf("binding = %+v", b)
	}
}

func TestIsTerminalIsFalseForDevNull(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("/dev/null is a character device but not a terminal")
	}
}
