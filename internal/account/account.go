// Package account ties a clone to the GitHub account the user chose for it.
// A user can be logged in to several accounts, so gh flow refuses to run until
// the clone is registered, and checks on every run that the active account is
// the registered one.
package account

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"
)

// Remote is the GitHub repository a clone's origin points to.
type Remote struct{ Host, Owner, Repo string }

// FullName is owner/repo.
func (r Remote) FullName() string { return r.Owner + "/" + r.Repo }

// Everything that comes from a remote URL or from the API is untrusted: it can
// start with "-" and be taken by git as an option, or carry terminal escape
// sequences that are later printed. These strict patterns are the only values
// that ever reach git or the terminal.
var (
	hostPattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
)

func validRepoName(name string) bool {
	return name != "." && name != ".." && repoPattern.MatchString(name)
}

var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// A remote URL can carry a token, so these errors never repeat it, nor the
// error of url.Parse, which quotes it.
var (
	errUnreadableRemote = errors.New("a remote URL is not a recognizable repository URL (see: git remote -v)")
	errRemoteShape      = errors.New("a remote URL does not look like <host>/<owner>/<repo> (see: git remote -v)")
)

// ParseRemote reads https, ssh:// and scp-like (git@host:owner/repo) URLs.
func ParseRemote(raw string) (Remote, error) {
	var host, path string
	switch {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil {
			return Remote{}, errUnreadableRemote
		}
		host, path = u.Hostname(), u.Path
	case scpLike.MatchString(raw):
		m := scpLike.FindStringSubmatch(raw)
		host, path = m[1], m[2]
	default:
		return Remote{}, errUnreadableRemote
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if host == "" || len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Remote{}, errRemoteShape
	}
	r := Remote{Host: strings.ToLower(host), Owner: parts[0], Repo: parts[1]}
	if !hostPattern.MatchString(r.Host) || !ownerPattern.MatchString(r.Owner) || !validRepoName(r.Repo) {
		return Remote{}, errors.New("the origin remote has characters that are not valid in a GitHub host, owner or repository name")
	}
	return r, nil
}

// Origin returns the repository the clone in dir points to. Every URL origin
// pushes to must be that same repository: gh flow verifies one repository, and
// must not push, force push or delete a branch in another.
func Origin(dir string) (Remote, error) {
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output() // #nosec G204 -- dir is the clone path chosen by this program, argument list, no shell
	if err != nil {
		return Remote{}, errors.New("this repository has no remote named origin")
	}
	fetch, err := ParseRemote(strings.TrimSpace(string(out)))
	if err != nil {
		return Remote{}, err
	}
	out, err = exec.Command("git", "-C", dir, "remote", "get-url", "--push", "--all", "origin").Output() // #nosec G204 -- dir is the clone path chosen by this program, argument list, no shell
	if err != nil {
		return Remote{}, errors.New("cannot read where origin pushes to")
	}
	for _, raw := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		push, err := ParseRemote(raw)
		if err != nil || push.Host != fetch.Host || !strings.EqualFold(push.Owner, fetch.Owner) || !strings.EqualFold(push.Repo, fetch.Repo) {
			return Remote{}, fmt.Errorf("origin pushes to a place other than %s/%s/%s; gh flow only pushes to the repository it verifies (see: git remote -v)", fetch.Host, fetch.Owner, fetch.Repo)
		}
	}
	return fetch, nil
}

// Binding is the registration of a clone: which host, account and repository.
type Binding struct{ Host, Login, Repo string }

// ValidHost reports whether s is a safe host name.
func ValidHost(s string) bool { return hostPattern.MatchString(s) }

// ValidFullName reports whether s is a safe <owner>/<repo>.
func ValidFullName(s string) bool {
	owner, repo, ok := strings.Cut(s, "/")
	return ok && ownerPattern.MatchString(owner) && validRepoName(repo)
}

// Validate checks every field against the strict patterns.
func (b Binding) Validate() error {
	owner, repo, ok := strings.Cut(b.Repo, "/")
	if !hostPattern.MatchString(b.Host) || !ownerPattern.MatchString(b.Login) ||
		!ok || !ownerPattern.MatchString(owner) || !validRepoName(repo) {
		return errors.New("the registration has values that are not a valid host, account or owner/repository")
	}
	return nil
}

// ErrNotRegistered means the clone has no binding yet.
var ErrNotRegistered = errors.New("this clone is not registered for gh flow; run: gh flow init")

// Load reads the binding from the clone's local git config.
func Load(dir string) (Binding, bool, error) {
	var stdout bytes.Buffer
	cmd := exec.Command("git", "-C", dir, "config", "--local", "--get-regexp", `^gh-flow\.`) // #nosec G204 -- dir is the clone path chosen by this program, argument list, no shell
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return Binding{}, false, nil
		}
		return Binding{}, false, err
	}
	var b Binding
	for _, line := range strings.Split(stdout.String(), "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "gh-flow.host":
			b.Host = value
		case "gh-flow.login":
			b.Login = value
		case "gh-flow.repo":
			b.Repo = value
		}
	}
	if b.Host == "" || b.Login == "" || b.Repo == "" {
		return Binding{}, false, errors.New("incomplete gh flow registration in .git/config; run: gh flow init")
	}
	if err := b.Validate(); err != nil {
		return Binding{}, false, fmt.Errorf("%w; run: gh flow init", err)
	}
	return b, true, nil
}

// Save writes the binding to the clone's local git config, never to a shared file.
func Save(dir string, b Binding) error {
	if err := b.Validate(); err != nil {
		return err
	}
	for k, v := range map[string]string{"host": b.Host, "login": b.Login, "repo": b.Repo} {
		// "--" ends the options, so a value can never be read as one. The
		// values are validated above, and exec uses no shell.
		cmd := exec.Command("git", "-C", dir, "config", "--local", "--", "gh-flow."+k, v) // #nosec G204 -- validated values, argument list, no shell
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("saving gh-flow.%s: %v: %s", k, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// Check fails unless the clone's origin and the active account are the
// registered ones. GitHub logins are case-insensitive.
func Check(b Binding, r Remote, active string) error {
	if !strings.EqualFold(b.Host, r.Host) || !strings.EqualFold(b.Repo, r.FullName()) {
		return fmt.Errorf("origin is %s/%s but this clone is registered for %s/%s; run: gh flow init",
			r.Host, r.FullName(), b.Host, b.Repo)
	}
	if !strings.EqualFold(b.Login, active) {
		return fmt.Errorf("this clone is registered for %s on %s, but the active gh account is %s; run: gh auth switch --hostname %s --user %s",
			b.Login, b.Host, active, b.Host, b.Login)
	}
	return nil
}

// Getter is the part of the API client used to read the authenticated user.
type Getter interface {
	Get(path string, response interface{}) error
}

// FetchLogin asks the API who the credentials belong to.
func FetchLogin(g Getter) (string, error) {
	var resp struct {
		Login string `json:"login"`
	}
	if err := g.Get("user", &resp); err != nil {
		return "", fmt.Errorf("reading the authenticated user: %w", err)
	}
	if resp.Login == "" {
		return "", errors.New("the API returned no login for the authenticated user")
	}
	if !ownerPattern.MatchString(resp.Login) {
		return "", errors.New("the API returned a login with unexpected characters")
	}
	return resp.Login, nil
}

// trustedHost says whether gh credentials may be sent to host. The host comes
// from the clone's origin remote, which a malicious repository controls, and
// go-gh hands out GH_ENTERPRISE_TOKEN for ANY non-github.com host. So only
// github.com, GitHub-hosted tenancies (<name>.ghe.com) and the hosts gh itself
// knows (hosts.yml or GH_HOST) are allowed. Matching is exact: go-gh's own
// normalization maps every *.github.com to github.com, which is wrong here.
func trustedHost(host string, known []string) bool {
	h := strings.ToLower(host)
	if !hostPattern.MatchString(h) {
		return false
	}
	if h == "github.com" || (strings.HasSuffix(h, ".ghe.com") && len(h) > len(".ghe.com")) {
		return true
	}
	for _, k := range known {
		if strings.ToLower(k) == h {
			return true
		}
	}
	return false
}

// Connect returns the login of the account gh would use on host together with
// the clients that proved it: REST and GraphQL share the one token that was
// looked up here. Later API calls must reuse them: looking the token up again
// would let a "gh auth switch" slip in between the identity check and the work.
func Connect(host string) (string, *api.RESTClient, *api.GraphQLClient, error) {
	if !trustedHost(host, auth.KnownHosts()) {
		return "", nil, nil, fmt.Errorf("%s is not a host gh knows, so no credentials are sent to it; if it is yours, run: gh auth login --hostname %s", host, host)
	}
	token, _ := auth.TokenForHost(host)
	if token == "" {
		return "", nil, nil, fmt.Errorf("no gh login for %s; run: gh auth login --hostname %s", host, host)
	}
	client, gql, err := newClients(api.ClientOptions{Host: host, AuthToken: token, Timeout: 15 * time.Second})
	if err != nil {
		return "", nil, nil, err
	}
	login, err := FetchLogin(client)
	if err != nil {
		return "", nil, nil, err
	}
	return login, client, gql, nil
}

// runnerOptions pins the destination of a CI job's token. Left empty, go-gh
// takes the API host and a unix socket from the gh configuration of the machine,
// which on a shared or self-hosted runner is not ours to trust.
func runnerOptions(host, token string) api.ClientOptions {
	apiHost := host // GitHub Enterprise Server serves the API on its own host
	if host == "github.com" || strings.HasSuffix(host, ".ghe.com") {
		apiHost = "api." + host
	}
	return api.ClientOptions{Host: host, APIHost: apiHost, AuthToken: token, Transport: http.DefaultTransport, Timeout: 15 * time.Second}
}

// ConnectRunner returns clients that send a CI job's token to host. The host
// must be the runner's own server.
func ConnectRunner(host, token string) (*api.RESTClient, *api.GraphQLClient, error) {
	if !ValidHost(host) || token == "" {
		return nil, nil, errors.New("a valid host name and a token are needed")
	}
	return newClients(runnerOptions(host, token))
}

// newClients builds the REST and GraphQL clients from the same options.
func newClients(opts api.ClientOptions) (*api.RESTClient, *api.GraphQLClient, error) {
	client, err := api.NewRESTClient(opts)
	if err != nil {
		return nil, nil, err
	}
	gql, err := api.NewGraphQLClient(opts)
	if err != nil {
		return nil, nil, err
	}
	return client, gql, nil
}

type ctxKey struct{}

// WithBinding stores the verified binding in ctx for the commands.
func WithBinding(ctx context.Context, b Binding) context.Context {
	return context.WithValue(ctx, ctxKey{}, b)
}

// FromContext returns the verified binding.
func FromContext(ctx context.Context) (Binding, bool) {
	b, ok := ctx.Value(ctxKey{}).(Binding)
	return b, ok
}
