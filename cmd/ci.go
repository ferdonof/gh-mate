package cmd

import (
	"errors"
	"net/url"
	"strings"

	"gh-flow/internal/account"
)

// ciCheck marks the one command that, inside GitHub Actions, runs without a
// registered clone: it only reads.
const ciCheck = "gh-flow/ci-check"

func inActions(d Deps) bool { return d.Getenv("GITHUB_ACTIONS") == "true" }

// connectRunner builds the connection from what the Actions runner provides. A
// job has no user account to register, only the token it was given, and that
// token goes to the runner's own server and nowhere else. Anything missing or
// unexpected stops before any request.
func connectRunner(d Deps) (account.Binding, Conn, error) {
	fail := func(msg string) (account.Binding, Conn, error) {
		return account.Binding{}, Conn{}, errors.New("GitHub Actions: " + msg)
	}
	server, err := url.Parse(d.Getenv("GITHUB_SERVER_URL"))
	if err != nil || server.Scheme != "https" || server.User != nil || server.Port() != "" ||
		server.Path != "" || server.RawQuery != "" || server.Fragment != "" {
		return fail("GITHUB_SERVER_URL is not a plain https://<host> address")
	}
	repo := d.Getenv("GITHUB_REPOSITORY")
	if !account.ValidFullName(repo) {
		return fail("GITHUB_REPOSITORY is not an <owner>/<repo>")
	}
	host := strings.ToLower(server.Hostname())
	if !account.ValidHost(host) {
		return fail("GITHUB_SERVER_URL has no valid host name")
	}
	token := d.Getenv("GH_TOKEN")
	if token == "" {
		token = d.Getenv("GITHUB_TOKEN")
	}
	if token == "" {
		return fail("no token; set GH_TOKEN to the job's token")
	}
	conn, err := d.ConnectToken(host, token)
	if err != nil {
		return account.Binding{}, Conn{}, err
	}
	return account.Binding{Host: host, Repo: repo}, conn, nil
}
