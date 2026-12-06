// Package ghapi reads what gh flow needs from GitHub through the REST API.
// Every GitHub operation goes through the API (never the gh executable), so
// tests can serve it from a fake. Everything that ends up in a URL is checked
// first, and a failed request is an error, never an empty answer.
package ghapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"

	"gh-flow/internal/account"
)

const (
	// MaxFileSize is the biggest file read from the repository (.gh-flow is tiny).
	MaxFileSize = 64 * 1024
	// MaxTags bounds the tag listing. GitHub returns every matching tag in one
	// response, so the bound protects memory; hitting it is an error, never a
	// silent truncation (a missing latest tag would hide a stale version).
	MaxTags = 10000
	perPage = 100
)

// REST is the part of the API client that is used.
type REST interface {
	Get(path string, response interface{}) error
	Post(path string, body io.Reader, response interface{}) error
}

// ErrNoPullRequest means the branch has no open PR.
var ErrNoPullRequest = errors.New("no open pull request for this branch")

var (
	refPattern    = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9._/-]*$`)
	prefixPattern = regexp.MustCompile(`^([A-Za-z0-9_.][A-Za-z0-9._-]*/)?$`)
)

// Client talks to one repository.
type Client struct {
	rest  REST
	repo  string
	owner string
}

// New checks the repository name and binds the client to it.
func New(rest REST, repo string) (*Client, error) {
	if !account.ValidFullName(repo) {
		return nil, fmt.Errorf("%q is not a valid <owner>/<repo>", repo)
	}
	owner, _, _ := strings.Cut(repo, "/")
	return &Client{rest: rest, repo: repo, owner: owner}, nil
}

// PullRequest is the part of a PR that the rules look at.
type PullRequest struct {
	URL    string // html_url, to be printed (sanitized by the caller)
	Number int
	State  string // "open" or "closed"
	Merged bool
	Head   string // head branch
	Base   string // base branch
	Labels []string
}

type prJSON struct {
	HTMLURL string `json:"html_url"`
	Number  int    `json:"number"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	Head    struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (p prJSON) pr() PullRequest {
	out := PullRequest{URL: p.HTMLURL, Number: p.Number, State: p.State, Merged: p.Merged, Head: p.Head.Ref, Base: p.Base.Ref}
	for _, l := range p.Labels {
		out.Labels = append(out.Labels, l.Name)
	}
	return out
}

func validRef(ref string) bool { return refPattern.MatchString(ref) && !strings.Contains(ref, "..") }

// PullRequest reads a PR by number.
func (c *Client) PullRequest(number int) (PullRequest, error) {
	if number <= 0 {
		return PullRequest{}, fmt.Errorf("%d is not a valid pull request number", number)
	}
	var p prJSON
	if err := c.rest.Get(fmt.Sprintf("repos/%s/pulls/%d", c.repo, number), &p); err != nil {
		return PullRequest{}, fmt.Errorf("reading pull request #%d: %w", number, err)
	}
	return p.pr(), nil
}

// PullRequestForBranch finds the single open PR whose head is branch.
func (c *Client) PullRequestForBranch(branch string) (PullRequest, error) {
	if !validRef(branch) {
		return PullRequest{}, fmt.Errorf("%q is not a branch name gh flow can look up", branch)
	}
	q := url.Values{"head": {c.owner + ":" + branch}, "state": {"open"}, "per_page": {fmt.Sprint(perPage)}}
	var list []prJSON
	if err := c.rest.Get("repos/"+c.repo+"/pulls?"+q.Encode(), &list); err != nil {
		return PullRequest{}, fmt.Errorf("looking for the pull request of %q: %w", branch, err)
	}
	var found []PullRequest
	for _, p := range list {
		if p.Head.Ref == branch {
			found = append(found, p.pr())
		}
	}
	switch len(found) {
	case 0:
		return PullRequest{}, ErrNoPullRequest
	case 1:
		return found[0], nil
	}
	return PullRequest{}, fmt.Errorf("several open pull requests have %q as head; use --pr <number>", branch)
}

// File reads a file at a ref. found is false when the file does not exist.
func (c *Client) File(path, ref string) (data []byte, found bool, err error) {
	if !validRef(path) {
		return nil, false, fmt.Errorf("%q is not a path gh flow can read", path)
	}
	if !validRef(ref) {
		return nil, false, fmt.Errorf("%q is not a ref gh flow can read from", ref)
	}
	var resp struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	q := url.Values{"ref": {ref}}
	err = c.rest.Get("repos/"+c.repo+"/contents/"+path+"?"+q.Encode(), &resp)
	var httpErr *api.HTTPError
	if errors.As(err, &httpErr) && httpErr.StatusCode == 404 {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading %s at %q: %w", path, ref, err)
	}
	if resp.Type != "file" || resp.Encoding != "base64" {
		return nil, false, fmt.Errorf("%s at %q is not a regular base64 file", path, ref)
	}
	if len(resp.Content) > MaxFileSize*2 {
		return nil, false, fmt.Errorf("%s is too large", path)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(resp.Content))
	if err != nil {
		return nil, false, fmt.Errorf("%s: invalid content: %w", path, err)
	}
	if len(raw) > MaxFileSize {
		return nil, false, fmt.Errorf("%s is too large", path)
	}
	return raw, true, nil
}

// Tags lists the names of the tags that start with prefix ("" for all, or
// "<service>/"). Measured against github.com: git/matching-refs returns every
// matching ref in a single response and ignores page and per_page, so there is
// exactly one request.
func (c *Client) Tags(prefix string) ([]string, error) {
	if !prefixPattern.MatchString(prefix) || strings.Contains(prefix, "..") {
		return nil, fmt.Errorf("%q is not a tag prefix gh flow can list", prefix)
	}
	var refs []struct {
		Ref string `json:"ref"`
	}
	if err := c.rest.Get("repos/"+c.repo+"/git/matching-refs/tags/"+prefix, &refs); err != nil {
		return nil, fmt.Errorf("listing the tags under %q: %w", prefix, err)
	}
	if len(refs) > MaxTags {
		return nil, fmt.Errorf("too many tags under %q: more than %d", prefix, MaxTags)
	}
	var names []string
	for _, r := range refs {
		if name, ok := strings.CutPrefix(r.Ref, "refs/tags/"); ok {
			names = append(names, name)
		}
	}
	return names, nil
}

// NewPullRequest is what CreatePullRequest sends. PRs are always created as drafts.
type NewPullRequest struct{ Title, Body, Head, Base string }

// CreatePullRequest opens a draft PR. It fails closed: an answer without a PR
// number is an error, never a success.
func (c *Client) CreatePullRequest(n NewPullRequest) (PullRequest, error) {
	if strings.TrimSpace(n.Title) == "" || !validRef(n.Head) || !validRef(n.Base) {
		return PullRequest{}, errors.New("cannot open a pull request with an empty title or a branch name gh flow cannot send")
	}
	body, err := json.Marshal(map[string]any{"title": n.Title, "body": n.Body, "head": n.Head, "base": n.Base, "draft": true})
	if err != nil {
		return PullRequest{}, err
	}
	var p prJSON
	if err := c.rest.Post("repos/"+c.repo+"/pulls", bytes.NewReader(body), &p); err != nil {
		return PullRequest{}, fmt.Errorf("opening the pull request for %q: %w", n.Head, err)
	}
	if p.Number <= 0 {
		return PullRequest{}, errors.New("the API did not return the number of the new pull request")
	}
	return p.pr(), nil
}

var labelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/ -]*$`)

// AddLabels adds labels to a PR. Adding one that is already there changes
// nothing, so it is safe to repeat.
func (c *Client) AddLabels(number int, labels ...string) error {
	if number <= 0 {
		return fmt.Errorf("%d is not a valid pull request number", number)
	}
	for _, l := range labels {
		if !labelPattern.MatchString(l) || len(l) > 50 {
			return fmt.Errorf("%q is not a label gh flow can send", l)
		}
	}
	body, err := json.Marshal(map[string]any{"labels": labels})
	if err != nil {
		return err
	}
	var out []struct{}
	if err := c.rest.Post(fmt.Sprintf("repos/%s/issues/%d/labels", c.repo, number), bytes.NewReader(body), &out); err != nil {
		return fmt.Errorf("labelling pull request #%d: %w", number, err)
	}
	return nil
}
