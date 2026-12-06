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
	"net/url"
	"os/exec"
	"regexp"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"
)

// Remote is the GitHub repository a clone's origin points to.
type Remote struct{ Host, Owner, Repo string }

// FullName is owner/repo.
func (r Remote) FullName() string { return r.Owner + "/" + r.Repo }

var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// ParseRemote reads https, ssh:// and scp-like (git@host:owner/repo) URLs.
func ParseRemote(raw string) (Remote, error) {
	var host, path string
	switch {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil {
			return Remote{}, fmt.Errorf("remote %q: %w", raw, err)
		}
		host, path = u.Hostname(), u.Path
	case scpLike.MatchString(raw):
		m := scpLike.FindStringSubmatch(raw)
		host, path = m[1], m[2]
	default:
		return Remote{}, fmt.Errorf("remote %q is not a recognizable repository URL", raw)
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if host == "" || len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Remote{}, fmt.Errorf("remote %q does not look like <host>/<owner>/<repo>", raw)
	}
	return Remote{Host: strings.ToLower(host), Owner: parts[0], Repo: parts[1]}, nil
}

// Origin returns the repository the clone in dir points to.
func Origin(dir string) (Remote, error) {
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return Remote{}, errors.New("this repository has no remote named origin")
	}
	return ParseRemote(strings.TrimSpace(string(out)))
}

// Binding is the registration of a clone: which host, account and repository.
type Binding struct{ Host, Login, Repo string }

// ErrNotRegistered means the clone has no binding yet.
var ErrNotRegistered = errors.New("this clone is not registered for gh flow; run: gh flow init")

// Load reads the binding from the clone's local git config.
func Load(dir string) (Binding, bool, error) {
	var stdout bytes.Buffer
	cmd := exec.Command("git", "-C", dir, "config", "--local", "--get-regexp", `^gh-flow\.`)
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
	return b, true, nil
}

// Save writes the binding to the clone's local git config, never to a shared file.
func Save(dir string, b Binding) error {
	for k, v := range map[string]string{"host": b.Host, "login": b.Login, "repo": b.Repo} {
		if out, err := exec.Command("git", "-C", dir, "config", "--local", "gh-flow."+k, v).CombinedOutput(); err != nil {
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
	return resp.Login, nil
}

// trustedHost says whether gh credentials may be sent to host. The host comes
// from the clone's origin remote, which a malicious repository controls, and
// go-gh hands out GH_ENTERPRISE_TOKEN for ANY non-github.com host. So only
// github.com, GitHub-hosted tenancies and the hosts gh itself knows (hosts.yml
// or GH_HOST) are allowed.
func trustedHost(host string, known []string) bool {
	h := auth.NormalizeHostname(host)
	if h == "" {
		return false
	}
	if h == "github.com" || auth.IsTenancy(h) {
		return true
	}
	for _, k := range known {
		if auth.NormalizeHostname(k) == h {
			return true
		}
	}
	return false
}

// Active returns the login of the account gh would use on host.
func Active(host string) (string, error) {
	if !trustedHost(host, auth.KnownHosts()) {
		return "", fmt.Errorf("%s is not a host gh knows, so no credentials are sent to it; if it is yours, run: gh auth login --hostname %s", host, host)
	}
	token, _ := auth.TokenForHost(host)
	if token == "" {
		return "", fmt.Errorf("no gh login for %s; run: gh auth login --hostname %s", host, host)
	}
	client, err := api.NewRESTClient(api.ClientOptions{Host: host, AuthToken: token})
	if err != nil {
		return "", err
	}
	return FetchLogin(client)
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
