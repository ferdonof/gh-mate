package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/spf13/cobra"

	"gh-mate/internal/account"
)

type env struct {
	noPRs         bool                  // a commit nobody asked about before has no PR, as GitHub says for a merge commit
	knownToGitHub func(sha string) bool // when set, GitHub does not know a commit that is not on origin yet (HTTP 422)
	sleep         func(context.Context, time.Duration) error
	revision      string
	dir           string
	active        string // account the fake gh reports
	ran           bool   // the probe command ran
	out           *bytes.Buffer
	errOut        *bytes.Buffer
	pages         map[string]string // canned API answers by exact request path
	calls         []string          // API paths requested

	postPages  map[string]string // canned answers to writes by exact path
	posts      []string          // "path body" of every write
	putPages   map[string]string // canned answers to PUTs by exact path ("" is success)
	puts       []string          // "path body" of every PUT
	onPut      func(path string) // what the server does when it accepts a PUT
	gqls       []string          // "variables" of every GraphQL call
	patches    []string          // "path body" of every PATCH
	patchPages map[string]string // canned answers to PATCHes by exact path
	in         io.Reader         // replaces the text typed by the user
	onPatch    func()            // what happens while the server handles a PATCH
	gqlErr     error
	origin     func(dir string) (account.Remote, error)
	now        func() time.Time
}

// Post records the write and serves the canned answer.
func (e *env) Post(path string, body io.Reader, resp interface{}) error {
	data, _ := io.ReadAll(body)
	e.posts = append(e.posts, path+" "+string(data))
	out, ok := e.postPages[path]
	if !ok {
		return errors.New("unexpected API write: " + path)
	}
	if strings.HasPrefix(out, "HTTP ") {
		var code int
		_, _ = fmt.Sscanf(out, "HTTP %d", &code)
		return &api.HTTPError{StatusCode: code, Message: "stub"}
	}
	return json.Unmarshal([]byte(out), resp)
}

// Put records the write; a merge needs a canned answer, and onPut plays the
// server's side effect (merging in the bare repository).
func (e *env) Put(path string, body io.Reader, resp interface{}) error {
	data, _ := io.ReadAll(body)
	e.puts = append(e.puts, path+" "+string(data))
	out, ok := e.putPages[path]
	if !ok {
		return errors.New("unexpected API PUT: " + path)
	}
	if strings.HasPrefix(out, "HTTP ") {
		var code int
		_, _ = fmt.Sscanf(out, "HTTP %d", &code)
		return &api.HTTPError{StatusCode: code, Message: "stub"}
	}
	if e.onPut != nil {
		e.onPut(path)
	}
	return nil
}

// Do records the GraphQL call and answers that the PR is no longer a draft.
func (e *env) Do(_ string, vars map[string]interface{}, resp interface{}) error {
	e.gqls = append(e.gqls, fmt.Sprint(vars))
	if e.gqlErr != nil {
		return e.gqlErr
	}
	return json.Unmarshal([]byte(`{"markPullRequestReadyForReview":{"pullRequest":{"isDraft":false}}}`), resp)
}

// Patch records the write and serves the canned answer.
func (e *env) Patch(path string, body io.Reader, resp interface{}) error {
	data, _ := io.ReadAll(body)
	e.patches = append(e.patches, path+" "+string(data))
	if e.onPatch != nil {
		e.onPatch()
	}
	out, ok := e.patchPages[path]
	if !ok {
		return errors.New("unexpected API PATCH: " + path)
	}
	if strings.HasPrefix(out, "HTTP ") {
		var code int
		_, _ = fmt.Sscanf(out, "HTTP %d", &code)
		return &api.HTTPError{StatusCode: code, Message: "stub"}
	}
	return json.Unmarshal([]byte(out), resp)
}

// Get serves the canned pages; an unexpected path fails the test.
func (e *env) Get(path string, resp interface{}) error {
	e.calls = append(e.calls, path)
	body, ok := e.pages[path]
	// No test repository has the file of the old name unless it says so.
	// Nor a PR template, nor a changelog on the server.
	if !ok && (strings.Contains(strings.ToLower(path), "/pull_request_template.md?") || strings.Contains(path, "/contents/CHANGELOG.md?")) {
		return &api.HTTPError{StatusCode: 404, Message: "stub"}
	}
	if !ok && e.noPRs && strings.Contains(path, "/commits/") && strings.HasSuffix(path, "/pulls?per_page=100") {
		sha := strings.TrimSuffix(path[strings.Index(path, "/commits/")+len("/commits/"):], "/pulls?per_page=100")
		if e.knownToGitHub != nil && !e.knownToGitHub(sha) {
			return &api.HTTPError{StatusCode: 422, Message: "No commit found for SHA: " + sha}
		}
		return json.Unmarshal([]byte("[]"), resp)
	}
	if !ok && strings.Contains(path, "/contents/.gh-flow?") {
		return &api.HTTPError{StatusCode: 404, Message: "stub"}
	}
	if !ok {
		return errors.New("unexpected API request: " + path)
	}
	if strings.HasPrefix(body, "HTTP ") {
		var code int
		_, _ = fmt.Sscanf(body, "HTTP %d", &code)
		msg := "stub"
		if parts := strings.SplitN(body, " ", 3); len(parts) == 3 {
			msg = parts[2]
		}
		return &api.HTTPError{StatusCode: code, Message: msg}
	}
	return json.Unmarshal([]byte(body), resp)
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

// run executes gh mate with the fake account and a probe command that stands
// for any real command.
func (e *env) run(interactive bool, stdin string, args ...string) error {
	root := NewRoot(Deps{
		Dir: e.dir,
		Connect: func(host string) (Conn, error) {
			if e.active == "" {
				return Conn{}, errors.New("no gh login for " + host)
			}
			return Conn{Login: e.active, REST: e, GraphQL: e}, nil
		},
		Origin:      e.origin,
		Now:         e.now,
		Revision:    func() string { return e.revision },
		Interactive: interactive,
		In:          e.input(stdin),
		Sleep:       e.sleep,
	})
	root.AddCommand(&cobra.Command{Use: "probe", RunE: func(c *cobra.Command, _ []string) error {
		e.ran = true
		if _, ok := account.FromContext(c.Context()); !ok {
			return errors.New("binding missing from the context")
		}
		return nil
	}})
	// writes tries every kind of write with the clients a command is given.
	var dry bool
	writes := &cobra.Command{Use: "writes", RunE: func(c *cobra.Command, _ []string) error {
		rest, _ := restFrom(c.Context())
		gql, _ := graphQLFrom(c.Context())
		for _, err := range []error{
			rest.Post("x", strings.NewReader("{}"), nil),
			rest.Put("x", strings.NewReader("{}"), nil),
			rest.Patch("x", strings.NewReader("{}"), nil),
			gql.Do("mutation { x }", nil, nil),
		} {
			if !errors.Is(err, errDryRun) {
				return fmt.Errorf("a write got through: %v", err)
			}
		}
		return nil
	}}
	addDryRun(writes, &dry)
	root.AddCommand(writes)
	e.out.Reset()
	e.errOut.Reset()
	e.ran = false
	root.SetOut(e.out)
	root.SetErr(e.errOut)
	root.SetArgs(args)
	return root.Execute()
}

func TestRootHelp(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	if err := e.run(false, "", "--help"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "Gitflow") {
		t.Errorf("help does not mention Gitflow:\n%s", e.out)
	}
}

func TestUnknownCommandFails(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	if err := e.run(false, "", "nope"); err == nil {
		t.Error("expected an error for an unknown command")
	}
}

func TestCommandsRefuseToRunUnregistered(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	err := e.run(false, "", "probe")
	if err == nil || !strings.Contains(err.Error(), "gh mate init") {
		t.Fatalf("err = %v", err)
	}
	if e.ran {
		t.Error("the command must not run when the clone is not registered")
	}
}

func TestHelpAndInitDoNotNeedRegistration(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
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
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	err := e.run(false, "", "init", "--login", "bob")
	if err == nil || !strings.Contains(err.Error(), "gh auth switch --hostname github.com --user bob") {
		t.Fatalf("err = %v", err)
	}
	if _, ok, _ := account.Load(e.dir); ok {
		t.Error("nothing must be saved")
	}
}

func TestInitNonInteractiveRequiresLogin(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	err := e.run(false, "", "init")
	if err == nil || !strings.Contains(err.Error(), "--login") {
		t.Fatalf("err = %v", err)
	}
	if _, ok, _ := account.Load(e.dir); ok {
		t.Error("nothing must be saved")
	}
}

func TestInitInteractiveAsksForConfirmation(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	if err := e.run(true, "n\n", "init"); err == nil {
		t.Error("answering n must abort")
	}
	if _, ok, _ := account.Load(e.dir); ok {
		t.Error("nothing must be saved after n")
	}
	if err := e.run(true, "y\n", "init"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.out.String(), "alice") || !strings.Contains(e.out.String(), "acme/gh-mate") {
		t.Errorf("the prompt must name the account and the repository:\n%s", e.out)
	}
	if b, ok, _ := account.Load(e.dir); !ok || b.Login != "alice" {
		t.Errorf("binding = %+v ok=%v", b, ok)
	}
}

func TestInitFailsWhenNotLoggedIn(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.active = ""
	if err := e.run(false, "", "init", "--login", "alice"); err == nil {
		t.Error("expected an error")
	}
}

func TestSwitchingAccountBlocksCommands(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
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
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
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
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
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

// ---- gh mate check

func (e *env) register(t *testing.T) {
	t.Helper()
	if err := e.run(false, "", "init", "--login", "alice"); err != nil {
		t.Fatal(err)
	}
}

func (e *env) checkout(t *testing.T, branch string) {
	t.Helper()
	if out, err := exec.Command("git", "-C", e.dir, "checkout", "-q", "-b", branch).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

const prPath = "repos/acme/gh-mate/pulls/7"
const cfgDevelop = "repos/acme/gh-mate/contents/.gh-mate?ref=develop"
const cfgMain = "repos/acme/gh-mate/contents/.gh-mate?ref=main"

func pr(head, base string, labels ...string) string {
	var ls []string
	for _, l := range labels {
		ls = append(ls, fmt.Sprintf(`{"name":%q}`, l))
	}
	return fmt.Sprintf(`{"number":7,"state":"open","head":{"ref":%q},"base":{"ref":%q},"labels":[%s]}`, head, base, strings.Join(ls, ","))
}

func TestCheckPassesAValidPR(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{prPath: pr("feature/proj-31-login", "develop"), cfgDevelop: "HTTP 404"}
	if err := e.run(false, "", "check", "--pr", "7"); err != nil {
		t.Fatalf("err = %v\n%s", err, e.out)
	}
	if !strings.Contains(e.out.String(), "follows the Gitflow model") {
		t.Errorf("out = %q", e.out)
	}
}

func TestCheckFailsAndExplainsEveryBrokenRule(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{prPath: pr("release/billing-1.5.0", "develop"), cfgDevelop: "[services]\n"}
	e.pages[cfgDevelop] = "HTTP 404"
	err := e.run(false, "", "check", "--pr", "7")
	if err == nil {
		t.Fatal("expected a failure")
	}
	for _, w := range []string{"[target]", "[label]", "main"} {
		if !strings.Contains(e.out.String(), w) {
			t.Errorf("output missing %q:\n%s", w, e.out)
		}
	}
	if !strings.Contains(err.Error(), "failed") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckReadsTheConfigFromTheTargetBranchNeverFromTheHead(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{
		prPath:  pr("release/billing-1.5.0", "main", "release-type/minor"),
		cfgMain: base64File("[services]\n    list = billing\n"),
		"repos/acme/gh-mate/git/matching-refs/tags/billing/": `[{"ref":"refs/tags/billing/1.4.0"}]`,
	}
	if err := e.run(false, "", "check", "--pr", "7"); err != nil {
		t.Fatalf("err = %v\n%s", err, e.out)
	}
	for _, c := range e.calls {
		if strings.Contains(c, "release") {
			t.Errorf("the head branch must never be used to read the config: %s", c)
		}
	}
}

func base64File(content string) string {
	return fmt.Sprintf(`{"type":"file","encoding":"base64","content":%q}`, base64.StdEncoding.EncodeToString([]byte(content)))
}

func TestCheckCatchesAStaleRelease(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{
		prPath:  pr("release/billing-1.5.0", "main", "release-type/minor"),
		cfgMain: base64File("[services]\n    list = billing\n"),
		"repos/acme/gh-mate/git/matching-refs/tags/billing/": `[{"ref":"refs/tags/billing/1.5.0"}]`,
	}
	if err := e.run(false, "", "check", "--pr", "7"); err == nil || !strings.Contains(e.out.String(), "[stale-version]") {
		t.Fatalf("err = %v\n%s", err, e.out)
	}
}

func TestCheckFailsClosedWhenTheAPIFails(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{
		prPath:  pr("release/billing-1.5.0", "main", "release-type/minor"),
		cfgMain: base64File("[services]\n    list = billing\n"),
		"repos/acme/gh-mate/git/matching-refs/tags/billing/": "HTTP 500",
	}
	err := e.run(false, "", "check", "--pr", "7")
	if err == nil || strings.Contains(e.out.String(), "follows the Gitflow model") {
		t.Fatalf("an API failure must never pass: err=%v out=%q", err, e.out)
	}
	e.pages = map[string]string{prPath: "HTTP 500"}
	if err := e.run(false, "", "check", "--pr", "7"); err == nil {
		t.Error("an unreadable PR must fail")
	}
}

func TestCheckUsesTheCurrentBranchWithoutPR(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.checkout(t, "feature/proj-31-login")
	e.pages = map[string]string{
		"repos/acme/gh-mate/pulls?head=acme%3Afeature%2Fproj-31-login&per_page=100&state=open": "[" + pr("feature/proj-31-login", "develop") + "]",
		cfgDevelop: "HTTP 404",
	}
	if err := e.run(false, "", "check"); err != nil {
		t.Fatalf("err = %v\n%s", err, e.out)
	}
}

func TestCheckWithoutPRTellsWhenThereIsNone(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.checkout(t, "feature/proj-31-login")
	e.pages = map[string]string{"repos/acme/gh-mate/pulls?head=acme%3Afeature%2Fproj-31-login&per_page=100&state=open": "[]"}
	err := e.run(false, "", "check")
	if err == nil || !strings.Contains(err.Error(), "--pr") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckOnlyValidatesOpenPRs(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	for _, state := range []string{`"state":"closed","merged":true`, `"state":"closed","merged":false`} {
		e.pages = map[string]string{prPath: fmt.Sprintf(`{"number":7,%s,"head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"},"labels":[]}`, state)}
		err := e.run(false, "", "check", "--pr", "7")
		if err == nil || !strings.Contains(err.Error(), "not open") {
			t.Errorf("%s: err = %v", state, err)
		}
		if len(e.calls) != 1 {
			t.Errorf("a PR that is not open must not trigger more requests: %v", e.calls)
		}
		e.calls = nil
	}
}

func TestCheckRejectsABadPRNumber(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	for _, n := range []string{"0", "-4", "abc"} {
		if err := e.run(false, "", "check", "--pr", n); err == nil {
			t.Errorf("--pr %s: expected an error", n)
		}
	}
	if len(e.calls) != 0 {
		t.Errorf("a bad number must not reach the API: %v", e.calls)
	}
}

func TestCheckNeedsARegisteredClone(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	err := e.run(false, "", "check", "--pr", "7")
	if err == nil || !strings.Contains(err.Error(), "gh mate init") {
		t.Errorf("err = %v", err)
	}
	if len(e.calls) != 0 {
		t.Errorf("nothing may be requested before the registration is verified: %v", e.calls)
	}
}

func TestCheckPrintsNoRawControlCharactersFromTheAPI(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{prPath: pr("feature/proj-1-x", "dev\x1b[31m"), "repos/acme/gh-mate/contents/.gh-mate?ref=dev%1B%5B31m": "HTTP 404"}
	_ = e.run(false, "", "check", "--pr", "7")
	if strings.ContainsAny(e.out.String()+e.errOut.String(), "\x1b") {
		t.Errorf("raw escape in the output: %q %q", e.out, e.errOut)
	}
}

func TestSanitizeNeverLetsControlCharactersReachTheTerminal(t *testing.T) {
	cases := map[string]string{
		"plain error":              "plain error",
		"a\x1b[31mred\x1b[0m":      "a?[31mred?[0m",
		"line1\nline2\r\n":         "line1?line2??",
		"bell\x07 nul\x00 del\x7f": "bell? nul? del?",
		"c1 \u009b31m":             "c1 ?31m",
		"unicode ok: año, 日本語, ✓":  "unicode ok: año, 日本語, ✓",
		"bad utf8 \xff\xfe":        "bad utf8 ??",
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func (e *env) input(stdin string) io.Reader {
	if e.in != nil {
		return e.in
	}
	return strings.NewReader(stdin)
}

// git explains itself over several lines. They are kept, indented so that
// nothing inside an error can pass for a line of gh mate's own output.
func TestSanitizeErrorKeepsTheLinesIndented(t *testing.T) {
	for in, want := range map[string]string{
		"one line":                  "one line",
		"first\nsecond\n\nfourth\n": "first\n  second\n\n  fourth",
		"windows\r\nending":         "windows\n  ending",
		"error:\n\tfile.go":         "error:\n      file.go",
		"overwrite\rthis":           "overwrite?this",
		"colour \x1b[31m\nbell\a":   "colour ?[31m\n  bell?",
	} {
		if got := SanitizeError(in); got != want {
			t.Errorf("SanitizeError(%q) = %q, want %q", in, got, want)
		}
	}
}

func checkDoc(t *testing.T, e *env) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout must be one JSON document: %v\n%s", err, e.out)
	}
	for _, key := range []string{"schema", "pull_request", "ok", "violations"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("the key %q must never disappear: %s", key, e.out)
		}
	}
	return doc
}

func TestCheckJSONPrintsOkForAValidPR(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{prPath: pr("feature/proj-31-login", "develop"), cfgDevelop: "HTTP 404"}
	if err := e.run(false, "", "check", "--pr", "7", "--json"); err != nil {
		t.Fatalf("err = %v\n%s", err, e.out)
	}
	doc := checkDoc(t, e)
	req := doc["pull_request"].(map[string]any)
	if doc["schema"] != 1.0 || doc["ok"] != true || req["number"] != 7.0 || req["head"] != "feature/proj-31-login" || req["base"] != "develop" {
		t.Errorf("doc = %v", doc)
	}
	if v, ok := doc["violations"].([]any); !ok || len(v) != 0 {
		t.Errorf("violations must be an empty list: %v", doc["violations"])
	}
}

// A rule that fails is a result: the document says so and the command still
// fails, or the gate that CI runs would pass every PR.
func TestCheckJSONPrintsTheViolationsAndStillFails(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{
		prPath:  pr("release/billing-1.5.0", "main", "release-type/minor"),
		cfgMain: base64File("[services]\n    list = billing\n"),
		"repos/acme/gh-mate/git/matching-refs/tags/billing/": `[{"ref":"refs/tags/billing/1.5.0"}]`,
	}
	err := e.run(false, "", "check", "--pr", "7", "--json")
	if err == nil || strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("a violated rule must fail the command: %v", err)
	}
	doc := checkDoc(t, e)
	v, _ := doc["violations"].([]any)
	if doc["ok"] != false || len(v) != 1 || v[0].(map[string]any)["rule"] != "stale-version" || v[0].(map[string]any)["message"] == "" {
		t.Errorf("doc = %v", doc)
	}
}

func TestCheckJSONPrintsNothingWhenAReadFails(t *testing.T) {
	e := newEnv(t, "https://github.com/acme/gh-mate.git")
	e.register(t)
	e.pages = map[string]string{prPath: "HTTP 500"}
	err := e.run(false, "", "check", "--pr", "7", "--json")
	if err == nil || strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("an unreadable PR must fail: %v", err)
	}
	if e.out.Len() != 0 {
		t.Errorf("an empty stdout is never read as ok, and a half document is worse: %q", e.out)
	}
}
