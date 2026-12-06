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
	// MaxChangelogSize is the limit for CHANGELOG.md, which only grows. The
	// contents API does not return files over 1 MiB anyway.
	MaxChangelogSize = 1024 * 1024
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

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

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
	Title  string
	// MergeSHA is the merge commit on the base branch; empty unless it is a
	// full 40-digit hash, so it can be trusted as a git object name.
	MergeSHA string
	Head     string // head branch
	Base     string // base branch
	Labels   []string
}

type prJSON struct {
	HTMLURL string `json:"html_url"`
	Number  int    `json:"number"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	// The list endpoints have no "merged"; merged_at is set exactly when merged.
	MergedAt *string `json:"merged_at"`
	Title    string  `json:"title"`
	MergeSHA *string `json:"merge_commit_sha"`
	Head     struct {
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
	out := PullRequest{URL: p.HTMLURL, Number: p.Number, State: p.State, Merged: p.Merged || p.MergedAt != nil, Title: p.Title, Head: p.Head.Ref, Base: p.Base.Ref}
	if p.MergeSHA != nil && shaPattern.MatchString(*p.MergeSHA) {
		out.MergeSHA = *p.MergeSHA
	}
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
	return c.FileUpTo(path, ref, MaxFileSize)
}

// FileUpTo is File with a larger size limit, for the few files that grow.
func (c *Client) FileUpTo(path, ref string, max int) (data []byte, found bool, err error) {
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
	if len(resp.Content) > max*2 {
		return nil, false, fmt.Errorf("%s is too large", path)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(resp.Content))
	if err != nil {
		return nil, false, fmt.Errorf("%s: invalid content: %w", path, err)
	}
	if len(raw) > max {
		return nil, false, fmt.Errorf("%s is too large", path)
	}
	return raw, true, nil
}

// TagRef is a tag and the object it points at. SHA is empty unless it is a
// full 40-digit hash.
type TagRef struct{ Name, SHA string }

// TagRefs lists the tags that start with prefix ("" for all, or "<service>/").
// Measured against github.com: git/matching-refs returns every matching ref in
// a single response and ignores page and per_page, so there is exactly one
// request.
func (c *Client) TagRefs(prefix string) ([]TagRef, error) {
	if !prefixPattern.MatchString(prefix) || strings.Contains(prefix, "..") {
		return nil, fmt.Errorf("%q is not a tag prefix gh flow can list", prefix)
	}
	var refs []struct {
		Ref    string `json:"ref"`
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := c.rest.Get("repos/"+c.repo+"/git/matching-refs/tags/"+prefix, &refs); err != nil {
		return nil, fmt.Errorf("listing the tags under %q: %w", prefix, err)
	}
	if len(refs) > MaxTags {
		return nil, fmt.Errorf("too many tags under %q: more than %d", prefix, MaxTags)
	}
	var out []TagRef
	for _, r := range refs {
		if name, ok := strings.CutPrefix(r.Ref, "refs/tags/"); ok {
			t := TagRef{Name: name}
			if shaPattern.MatchString(r.Object.SHA) {
				t.SHA = r.Object.SHA
			}
			out = append(out, t)
		}
	}
	return out, nil
}

// Tags lists the names of the tags that start with prefix.
func (c *Client) Tags(prefix string) ([]string, error) {
	refs, err := c.TagRefs(prefix)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range refs {
		names = append(names, r.Name)
	}
	return names, nil
}

func isNotFound(err error) bool {
	var httpErr *api.HTTPError
	return errors.As(err, &httpErr) && httpErr.StatusCode == 404
}

// MergedPullRequestForBranch finds the PR that was merged from branch. A PR
// that was closed without merging does not count; two merged PRs are ambiguous.
func (c *Client) MergedPullRequestForBranch(branch string) (PullRequest, error) {
	if !validRef(branch) {
		return PullRequest{}, fmt.Errorf("%q is not a branch name gh flow can look up", branch)
	}
	q := url.Values{"head": {c.owner + ":" + branch}, "state": {"all"}, "per_page": {fmt.Sprint(perPage)}}
	var list []prJSON
	if err := c.rest.Get("repos/"+c.repo+"/pulls?"+q.Encode(), &list); err != nil {
		return PullRequest{}, fmt.Errorf("looking for the merged pull request of %q: %w", branch, err)
	}
	var found []PullRequest
	for _, p := range list {
		if pr := p.pr(); p.Head.Ref == branch && pr.Merged {
			found = append(found, pr)
		}
	}
	switch len(found) {
	case 0:
		return PullRequest{}, ErrNoPullRequest
	case 1:
		return found[0], nil
	}
	return PullRequest{}, fmt.Errorf("several merged pull requests have %q as head; use --pr <number>", branch)
}

func (c *Client) createRef(ref, sha string) error {
	if !validRef(strings.TrimPrefix(strings.TrimPrefix(ref, "refs/tags/"), "refs/heads/")) || !shaPattern.MatchString(sha) {
		return fmt.Errorf("cannot create %q at %q: not a name and a full hash gh flow can send", ref, sha)
	}
	body, err := json.Marshal(map[string]string{"ref": ref, "sha": sha})
	if err != nil {
		return err
	}
	var out struct{}
	if err := c.rest.Post("repos/"+c.repo+"/git/refs", bytes.NewReader(body), &out); err != nil {
		return fmt.Errorf("creating %s: %w", ref, err)
	}
	return nil
}

// CreateTag creates a lightweight tag on a commit. It refuses to move one.
func (c *Client) CreateTag(name, sha string) error { return c.createRef("refs/tags/"+name, sha) }

// CreateBranch creates a branch at a commit.
func (c *Client) CreateBranch(name, sha string) error { return c.createRef("refs/heads/"+name, sha) }

// BranchExists asks the API whether the branch exists.
func (c *Client) BranchExists(name string) (bool, error) {
	if !validRef(name) {
		return false, fmt.Errorf("%q is not a branch name gh flow can look up", name)
	}
	var out struct{}
	err := c.rest.Get("repos/"+c.repo+"/git/ref/heads/"+name, &out)
	switch {
	case err == nil:
		return true, nil
	case isNotFound(err):
		return false, nil
	}
	return false, fmt.Errorf("looking for branch %q: %w", name, err)
}

// ReleaseExists asks the API whether a GitHub Release exists for the tag.
func (c *Client) ReleaseExists(tag string) (bool, error) {
	if !validRef(tag) {
		return false, fmt.Errorf("%q is not a tag name gh flow can look up", tag)
	}
	var out struct{}
	err := c.rest.Get("repos/"+c.repo+"/releases/tags/"+tag, &out)
	switch {
	case err == nil:
		return true, nil
	case isNotFound(err):
		return false, nil
	}
	return false, fmt.Errorf("looking for the release of %q: %w", tag, err)
}

// CreateRelease publishes a GitHub Release for an existing tag.
func (c *Client) CreateRelease(tag, name, notes string) error {
	if !validRef(tag) || strings.TrimSpace(name) == "" {
		return fmt.Errorf("cannot create a release for %q", tag)
	}
	body, err := json.Marshal(map[string]any{"tag_name": tag, "name": name, "body": notes, "draft": false})
	if err != nil {
		return err
	}
	var out struct{}
	if err := c.rest.Post("repos/"+c.repo+"/releases", bytes.NewReader(body), &out); err != nil {
		return fmt.Errorf("creating the release of %q: %w", tag, err)
	}
	return nil
}

// NewPullRequest is what CreatePullRequest sends. PRs are drafts unless Ready is set.
type NewPullRequest struct {
	Title, Body, Head, Base string
	Ready                   bool // open it ready for review instead of as a draft
}

// CreatePullRequest opens a draft PR. It fails closed: an answer without a PR
// number is an error, never a success.
func (c *Client) CreatePullRequest(n NewPullRequest) (PullRequest, error) {
	if strings.TrimSpace(n.Title) == "" || !validRef(n.Head) || !validRef(n.Base) {
		return PullRequest{}, errors.New("cannot open a pull request with an empty title or a branch name gh flow cannot send")
	}
	body, err := json.Marshal(map[string]any{"title": n.Title, "body": n.Body, "head": n.Head, "base": n.Base, "draft": !n.Ready})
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

// PullsOfCommit lists the pull requests a commit belongs to. A squash commit
// on develop belongs to the PR that was merged into it.
func (c *Client) PullsOfCommit(sha string) ([]PullRequest, error) {
	if !shaPattern.MatchString(sha) {
		return nil, fmt.Errorf("%q is not a full commit hash", sha)
	}
	var list []prJSON
	if err := c.rest.Get(fmt.Sprintf("repos/%s/commits/%s/pulls?per_page=%d", c.repo, sha, perPage), &list); err != nil {
		return nil, fmt.Errorf("looking for the pull requests of commit %s: %w", sha[:12], err)
	}
	out := make([]PullRequest, len(list))
	for i, p := range list {
		out[i] = p.pr()
	}
	return out, nil
}
