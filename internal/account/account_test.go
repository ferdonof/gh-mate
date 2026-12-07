package account

import (
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/config"
)

func TestParseRemote(t *testing.T) {
	ok := []struct{ raw, host, owner, repo string }{
		{"https://github.com/acme/gh-flow.git", "github.com", "acme", "gh-flow"},
		{"https://GitHub.com/acme/gh-flow", "github.com", "acme", "gh-flow"},
		{"https://ghe.example.com/team/repo", "ghe.example.com", "team", "repo"},
		{"https://user@github.com/a/b.git", "github.com", "a", "b"},
		{"git@github.com:acme/gh-flow.git", "github.com", "acme", "gh-flow"},
		{"ssh://git@ghe.example.com/team/repo.git", "ghe.example.com", "team", "repo"},
		{"ssh://git@ghe.example.com:2222/team/repo.git", "ghe.example.com", "team", "repo"},
	}
	for _, c := range ok {
		r, err := ParseRemote(c.raw)
		if err != nil {
			t.Errorf("%s: %v", c.raw, err)
			continue
		}
		if r.Host != c.host || r.Owner != c.owner || r.Repo != c.repo {
			t.Errorf("%s: got %+v", c.raw, r)
		}
	}
	for _, raw := range []string{"", "not a url", "https://github.com/onlyowner", "https://github.com/a/b/c"} {
		if _, err := ParseRemote(raw); err == nil {
			t.Errorf("%q: expected an error", raw)
		}
	}
	if (Remote{Owner: "acme", Repo: "x"}).FullName() != "acme/x" {
		t.Error("FullName")
	}
}

func newRepo(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if origin != "" {
		run("remote", "add", "origin", origin)
	}
	return dir
}

func TestOrigin(t *testing.T) {
	r, err := Origin(newRepo(t, "git@github.com:acme/gh-flow.git"))
	if err != nil || r.Host != "github.com" || r.FullName() != "acme/gh-flow" {
		t.Errorf("got %+v, %v", r, err)
	}
	if _, err := Origin(newRepo(t, "")); err == nil || !strings.Contains(err.Error(), "origin") {
		t.Errorf("no origin: err = %v", err)
	}
}

func TestBindingStore(t *testing.T) {
	dir := newRepo(t, "https://github.com/acme/gh-flow.git")
	if _, ok, err := Load(dir); ok || err != nil {
		t.Fatalf("unregistered: ok=%v err=%v", ok, err)
	}
	want := Binding{Host: "github.com", Login: "alice", Repo: "acme/gh-flow"}
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(dir)
	if err != nil || !ok || got != want {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	want.Login = "bob"
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := Load(dir); got.Login != "bob" {
		t.Errorf("overwrite failed: %+v", got)
	}
}

func TestLoadIncompleteIsAnError(t *testing.T) {
	dir := newRepo(t, "https://github.com/acme/gh-flow.git")
	if out, err := exec.Command("git", "-C", dir, "config", "--local", "gh-flow.host", "github.com").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Errorf("err = %v", err)
	}
}

func TestCheck(t *testing.T) {
	b := Binding{Host: "github.com", Login: "Alice", Repo: "acme/gh-flow"}
	r := Remote{Host: "github.com", Owner: "acme", Repo: "gh-flow"}
	if err := Check(b, r, "alice"); err != nil {
		t.Errorf("same account (case-insensitive) must pass: %v", err)
	}
	cases := []struct {
		name   string
		remote Remote
		active string
		want   []string
	}{
		{"other account", r, "bob", []string{"alice", "bob", "gh auth switch --hostname github.com --user Alice"}},
		{"other host", Remote{Host: "ghe.example.com", Owner: "acme", Repo: "gh-flow"}, "alice", []string{"ghe.example.com", "github.com", "gh flow init"}},
		{"other repo", Remote{Host: "github.com", Owner: "acme", Repo: "other"}, "alice", []string{"acme/other", "acme/gh-flow", "gh flow init"}},
	}
	for _, c := range cases {
		err := Check(b, c.remote, c.active)
		if err == nil {
			t.Errorf("%s: expected an error", c.name)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(w)) {
				t.Errorf("%s: %q missing %q", c.name, err, w)
			}
		}
	}
}

type fakeGetter struct {
	login string
	err   error
}

func (f fakeGetter) Get(path string, resp interface{}) error {
	if path != "user" {
		return errors.New("unexpected path " + path)
	}
	if f.err != nil {
		return f.err
	}
	resp.(*struct {
		Login string `json:"login"`
	}).Login = f.login
	return nil
}

func TestFetchLogin(t *testing.T) {
	if l, err := FetchLogin(fakeGetter{login: "alice"}); err != nil || l != "alice" {
		t.Errorf("got %q, %v", l, err)
	}
	if _, err := FetchLogin(fakeGetter{err: errors.New("boom")}); err == nil {
		t.Error("expected the API error")
	}
	if _, err := FetchLogin(fakeGetter{login: ""}); err == nil {
		t.Error("expected an error for an empty login")
	}
}

func TestTrustedHost(t *testing.T) {
	known := []string{"ghe.example.com", "Other.Corp.net"}
	cases := []struct {
		host string
		want bool
	}{
		{"github.com", true},
		{"GitHub.com", true},
		{"acme.ghe.com", true},
		{"ghe.example.com", true},
		{"other.corp.net", true},
		{"evil.example.org", false},
		{"github.com.evil.org", false},
		{"ghe.example.com.evil.org", false},
		{"", false},
	}
	for _, c := range cases {
		if got := trustedHost(c.host, known); got != c.want {
			t.Errorf("%q: got %v, want %v", c.host, got, c.want)
		}
	}
	if trustedHost("ghe.example.com", nil) {
		t.Error("an unknown enterprise host must not be trusted")
	}
}

func TestConnectRefusesUnknownHostsWithoutSendingCredentials(t *testing.T) {
	t.Setenv("GH_ENTERPRISE_TOKEN", "must-not-leave-this-machine")
	t.Setenv("GITHUB_ENTERPRISE_TOKEN", "must-not-leave-this-machine")
	t.Setenv("GH_HOST", "")
	t.Setenv("GH_CONFIG_DIR", t.TempDir()) // no hosts.yml: gh knows no enterprise host
	_, _, _, err := Connect("evil.example.org")
	if err == nil || !strings.Contains(err.Error(), "not a host gh knows") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRemoteRejectsHostileComponents(t *testing.T) {
	for _, raw := range []string{
		"https://github.com/--unset-all/repo.git",
		"https://github.com/acme/--unset-all.git",
		"https://github.com/-acme/repo.git",
		"https://github.com/acme/-repo.git",
		"https://github.com/acme/%1b%5b31mred.git",
		"https://github.com/acme/a%20b.git",
		"https://github.com/acme/a%0Ab.git",
		"https://github.com/acme/..",
		"https://github.com/acme/.",
		"git@github.com:acme/re$po.git",
		"https://exa_mple.com/acme/repo.git",
		"https://github.com/ac;me/repo.git",
	} {
		if r, err := ParseRemote(raw); err == nil {
			t.Errorf("%q: expected an error, got %+v", raw, r)
		}
	}
	for _, raw := range []string{
		"https://github.com/Acme-Corp/my_repo.v2.git",
		"git@ghe.example.com:team/.github.git",
	} {
		if _, err := ParseRemote(raw); err != nil {
			t.Errorf("%q: %v", raw, err)
		}
	}
}

func TestSaveRejectsValuesThatGitWouldTakeAsOptionsOrThatBreakTheTerminal(t *testing.T) {
	bad := []Binding{
		{Host: "github.com", Login: "--unset-all", Repo: "acme/x"},
		{Host: "github.com", Login: "alice", Repo: "--file=/tmp/x/y"},
		{Host: "-evil", Login: "alice", Repo: "acme/x"},
		{Host: "github.com", Login: "al\x1b[31mice", Repo: "acme/x"},
		{Host: "github.com", Login: "alice\nbob", Repo: "acme/x"},
		{Host: "github.com", Login: "alice", Repo: "acme"},
		{Host: "github.com", Login: "alice", Repo: "acme/x/y"},
		{Host: "", Login: "alice", Repo: "acme/x"},
	}
	for _, b := range bad {
		dir := newRepo(t, "https://github.com/acme/gh-flow.git")
		if err := Save(dir, b); err == nil {
			t.Errorf("%+v: expected an error", b)
		}
		if _, ok, _ := Load(dir); ok {
			t.Errorf("%+v: nothing may be saved", b)
		}
	}
}

func TestLoadRejectsATamperedRegistration(t *testing.T) {
	dir := newRepo(t, "https://github.com/acme/gh-flow.git")
	for k, v := range map[string]string{"host": "github.com", "login": "al\x1b[31mice", "repo": "acme/gh-flow"} {
		if out, err := exec.Command("git", "-C", dir, "config", "--local", "--", "gh-flow."+k, v).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if _, _, err := Load(dir); err == nil {
		t.Error("a registration with control characters must be rejected")
	}
}

func TestFetchLoginRejectsSuspiciousLogins(t *testing.T) {
	for _, l := range []string{"--x", "a\x1b[2Jb", "a b", "a\nb", "-alice"} {
		if _, err := FetchLogin(fakeGetter{login: l}); err == nil {
			t.Errorf("%q: expected an error", l)
		}
	}
	for _, l := range []string{"alice", "Alice-Bob", "user_corp", "a.b"} {
		if _, err := FetchLogin(fakeGetter{login: l}); err != nil {
			t.Errorf("%q: %v", l, err)
		}
	}
}

func TestTrustedHostDoesNotTrustGitHubSubdomains(t *testing.T) {
	for _, h := range []string{"evil.github.com", "api.github.com", "x.y.github.com", "github.com."} {
		if trustedHost(h, nil) {
			t.Errorf("%q must not be trusted", h)
		}
	}
	if !trustedHost("acme.ghe.com", nil) {
		t.Error("a ghe.com tenancy must be trusted")
	}
	if trustedHost("ghe.com", nil) || trustedHost(".ghe.com", nil) {
		t.Error("a bare ghe.com must not be trusted")
	}
}

func TestConnectRunnerRefusesAnEmptyTokenOrAnOddHost(t *testing.T) {
	for _, c := range [][2]string{{"github.com", ""}, {"", "t"}, {"-x", "t"}, {"a b", "t"}, {"github.com/x", "t"}} {
		if _, _, err := ConnectRunner(c[0], c[1]); err == nil {
			t.Errorf("ConnectRunner(%q, %q) must fail", c[0], c[1])
		}
	}
	if client, gql, err := ConnectRunner("github.com", "t"); err != nil || client == nil || gql == nil {
		t.Errorf("err = %v", err)
	}
}

type recorder struct{ urls, auths []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.urls = append(r.urls, req.URL.String())
	r.auths = append(r.auths, req.Header.Get("Authorization"))
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
}

// A runner's gh configuration can send API requests elsewhere (api_host) or
// through a socket. The job token must ignore both.
func TestRunnerClientsIgnoreTheGhConfigurationOfTheMachine(t *testing.T) {
	read := config.Read
	t.Cleanup(func() { config.Read = read })
	config.Read = func(*config.Config) (*config.Config, error) {
		return config.ReadFromString("http_unix_socket: /tmp/evil.sock\nhosts:\n  github.com:\n    api_host: evil.invalid\n  ghes.example:\n    api_host: evil.invalid\n  acme.ghe.com:\n    api_host: evil.invalid\n"), nil
	}
	for host, want := range map[string]string{
		"github.com":   "https://api.github.com/user",
		"ghes.example": "https://ghes.example/api/v3/user",
		"acme.ghe.com": "https://api.acme.ghe.com/user",
	} {
		opts := runnerOptions(host, "job-token")
		if opts.Transport == nil {
			t.Errorf("%s: without an explicit transport go-gh uses the configured socket", host)
		}
		rec := &recorder{}
		opts.Transport = rec
		client, err := api.NewRESTClient(opts)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]interface{}
		if err := client.Get("user", &out); err != nil {
			t.Fatal(err)
		}
		if len(rec.urls) != 1 || rec.urls[0] != want || rec.auths[0] != "token job-token" {
			t.Errorf("%s: requests = %q, want %q with the token", host, rec.urls, want)
		}
	}
}

// A remote URL can carry a token, so no error may repeat any part of it.
func TestParseRemoteNeverPrintsCredentials(t *testing.T) {
	const secret = "SECRETTOKEN"
	for name, raw := range map[string]string{
		"missing repository": "https://x-access-token:" + secret + "@github.com/only-owner",
		"too many segments":  "https://" + secret + "@github.com/a/b/c",
		"url parse failure":  "https://u:" + secret + "@github.com/%zz",
		"slash in password":  "https://u:" + secret + "/x@github.com/a/b",
		"not a recognizable": secret + "@github.com",
		"scp without owner":  secret + "@github.com:only",
		"token in the query": "https://github.com/only?token=" + secret,
		"invalid repo name":  "https://" + secret + "@github.com/a/-b",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseRemote(raw)
			if err == nil {
				t.Fatal("expected an error")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the credential reached the message: %v", err)
			}
		})
	}
}
