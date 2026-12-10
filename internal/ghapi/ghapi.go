// Package ghapi reads what gh mate needs from GitHub through the REST API.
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
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"

	"gh-mate/internal/config"

	"gh-mate/internal/account"
)

const (
	// MaxFileSize is the biggest file read from the repository (.gh-mate is tiny).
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
	Put(path string, body io.Reader, response interface{}) error
	Patch(path string, body io.Reader, response interface{}) error
}

// ErrNoPullRequest means the branch has no open PR.
var ErrNoPullRequest = errors.New("no open pull request for this branch")

var nodeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_=-]{1,100}$`)

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

var (
	refPattern    = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9._/-]*$`)
	prefixPattern = regexp.MustCompile(`^([A-Za-z0-9_.][A-Za-z0-9._-]*/)?$`)
)

// GraphQL is the part of the GraphQL client that is used.
type GraphQL interface {
	Do(query string, variables map[string]interface{}, response interface{}) error
}

// Client talks to one repository.
type Client struct {
	rest  REST
	gql   GraphQL
	repo  string
	owner string
}

// WithGraphQL returns the client with the GraphQL connection that proved the
// same account as the REST one.
func (c *Client) WithGraphQL(g GraphQL) *Client {
	d := *c
	d.gql = g
	return &d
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
	Draft    bool
	// NodeID is the GraphQL id of the PR; empty unless it has only the
	// characters of a node id.
	NodeID string
	// HeadSHA is the tip of the head branch; empty unless it is a full
	// 40-digit hash. HeadRepo is the repository the head lives in (a fork
	// differs from the base repository).
	HeadSHA  string
	HeadRepo string
	// Conflicts is true only when GitHub says the PR cannot be merged. Only
	// reading one PR tells: lists do not, and it is unknown while computed.
	Conflicts bool
	// Author is the login that opened the PR; empty when it was deleted.
	Author string
}

type prJSON struct {
	HTMLURL string `json:"html_url"`
	Number  int    `json:"number"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	// The list endpoints have no "merged"; merged_at is set exactly when merged.
	MergedAt  *string `json:"merged_at"`
	Title     string  `json:"title"`
	MergeSHA  *string `json:"merge_commit_sha"`
	Draft     bool    `json:"draft"`
	NodeID    string  `json:"node_id"`
	Mergeable *bool   `json:"mergeable"`
	User      *struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (p prJSON) pr() PullRequest {
	out := PullRequest{URL: p.HTMLURL, Number: p.Number, State: p.State, Merged: p.Merged || p.MergedAt != nil, Title: p.Title, Head: p.Head.Ref, Base: p.Base.Ref, Draft: p.Draft, Conflicts: p.Mergeable != nil && !*p.Mergeable}
	if p.User != nil {
		out.Author = p.User.Login
	}
	if nodeIDPattern.MatchString(p.NodeID) {
		out.NodeID = p.NodeID
	}
	if shaPattern.MatchString(p.Head.SHA) {
		out.HeadSHA = p.Head.SHA
	}
	if p.Head.Repo != nil {
		out.HeadRepo = p.Head.Repo.FullName
	}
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
		return PullRequest{}, fmt.Errorf("%q is not a branch name gh mate can look up", branch)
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
	data, found, err = c.FileUpTo(path, ref, MaxFileSize)
	if err != nil || found || path != ".gh-mate" {
		return data, found, err
	}
	// No configuration is only the defaults if there is none of the old name.
	_, old, err := c.FileUpTo(config.LegacyFile, ref, MaxFileSize)
	if err == nil && old {
		err = config.ErrLegacy
	}
	return nil, false, err
}

// FileUpTo is File with a larger size limit, for the few files that grow.
func (c *Client) FileUpTo(path, ref string, max int) (data []byte, found bool, err error) {
	if !validRef(path) {
		return nil, false, fmt.Errorf("%q is not a path gh mate can read", path)
	}
	if !validRef(ref) {
		return nil, false, fmt.Errorf("%q is not a ref gh mate can read from", ref)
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
		return nil, fmt.Errorf("%q is not a tag prefix gh mate can list", prefix)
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
		return PullRequest{}, fmt.Errorf("%q is not a branch name gh mate can look up", branch)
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
		return fmt.Errorf("cannot create %q at %q: not a name and a full hash gh mate can send", ref, sha)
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
		return false, fmt.Errorf("%q is not a branch name gh mate can look up", name)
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
		return false, fmt.Errorf("%q is not a tag name gh mate can look up", tag)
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

// CreateRelease publishes a GitHub Release for an existing tag. GitHub makes a
// new release the "latest" one of the repository unless it is told not to:
// notLatest is for the release of an old line.
func (c *Client) CreateRelease(tag, name, notes string, notLatest bool) error {
	if !validRef(tag) || strings.TrimSpace(name) == "" {
		return fmt.Errorf("cannot create a release for %q", tag)
	}
	fields := map[string]any{"tag_name": tag, "name": name, "body": notes, "draft": false}
	if notLatest {
		fields["make_latest"] = "false"
	}
	body, err := json.Marshal(fields)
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
		return PullRequest{}, errors.New("cannot open a pull request with an empty title or a branch name gh mate cannot send")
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
			return fmt.Errorf("%q is not a label gh mate can send", l)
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

// Merge merges a PR. The merge is pinned to sha, the head that was checked: if
// the branch moved after the checks, GitHub refuses instead of merging code
// nobody looked at.
func (c *Client) Merge(number int, method, sha string, title ...string) error {
	if number <= 0 || !shaPattern.MatchString(sha) {
		return fmt.Errorf("cannot merge #%d at %q: not a pull request number and a full hash", number, sha)
	}
	if method != "squash" && method != "merge" && method != "rebase" {
		return fmt.Errorf("%q is not a merge method", method)
	}
	fields := map[string]string{"merge_method": method, "sha": sha}
	if len(title) == 1 && title[0] != "" {
		fields["commit_title"] = title[0]
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var out struct{}
	if err := c.rest.Put(fmt.Sprintf("repos/%s/pulls/%d/merge", c.repo, number), bytes.NewReader(body), &out); err != nil {
		return fmt.Errorf("merging pull request #%d: %w", number, err)
	}
	return nil
}

// Check is one check run or commit status of a commit.
type Check struct {
	Name       string
	Done       bool
	Conclusion string
	App        int64 // the GitHub App of a check run; 0 when it is not known
	Status     bool  // a commit status; its App is only known once attributed
}

// Required is a status check that the rules of a branch ask for.
type Required struct {
	Context string
	App     int64 // the GitHub App that must report it; 0 for any
}

// planPattern is what GitHub answers, with 403, for a private repository whose
// plan has no branch rules.
var planPattern = regexp.MustCompile(`^Upgrade to GitHub (Pro|Team) or make this repository public to enable this feature\.$`)

func unavailableInPlan(err error) bool {
	var httpErr *api.HTTPError
	return errors.As(err, &httpErr) && forbidden(httpErr) && planPattern.MatchString(httpErr.Message)
}

// RequiredChecks lists the checks that the rules of branch require to merge
// into it, from classic branch protection and from repository and organization
// rulesets, sorted by name. Both reads work without admin rights (the
// protection endpoint itself does not). An answer that is not understood is an
// error, never "nothing is required".
func (c *Client) RequiredChecks(branch string) ([]Required, error) {
	if !validRef(branch) {
		return nil, fmt.Errorf("%q is not a branch name gh mate can look up", branch)
	}
	odd := func(what string) error {
		return fmt.Errorf("reading the required checks of %q: %s", branch, what)
	}
	apps := map[string]map[int64]bool{}
	add := func(name string, app *int64) error {
		if name == "" {
			return odd("a required check has no name")
		}
		var id int64
		// -1 is how classic protection says "any app".
		if app != nil && *app != -1 {
			if id = *app; id <= 0 {
				return odd("a required check names an app that is not valid")
			}
		}
		if apps[name] == nil {
			apps[name] = map[int64]bool{}
		}
		apps[name][id] = true
		return nil
	}

	var classic struct {
		Protection *struct {
			Required *struct {
				Contexts []string `json:"contexts"`
				Checks   []struct {
					Context string `json:"context"`
					AppID   *int64 `json:"app_id"`
				} `json:"checks"`
			} `json:"required_status_checks"`
		} `json:"protection"`
	}
	if err := c.rest.Get("repos/"+c.repo+"/branches/"+branch, &classic); err != nil {
		return nil, fmt.Errorf("reading the required checks of %q: %w", branch, err)
	}
	if classic.Protection == nil || classic.Protection.Required == nil ||
		classic.Protection.Required.Contexts == nil || classic.Protection.Required.Checks == nil {
		return nil, odd("GitHub did not say what the branch protection requires")
	}
	for _, ch := range classic.Protection.Required.Checks {
		if err := add(ch.Context, ch.AppID); err != nil {
			return nil, err
		}
	}
	for _, name := range classic.Protection.Required.Contexts {
		if err := add(name, nil); err != nil {
			return nil, err
		}
	}

	var rules []struct {
		Type       string          `json:"type"`
		Parameters json.RawMessage `json:"parameters"`
	}
	err := c.rest.Get(fmt.Sprintf("repos/%s/rules/branches/%s?per_page=%d", c.repo, branch, perPage), &rules)
	switch {
	case unavailableInPlan(err):
		rules = nil
	case err != nil:
		return nil, fmt.Errorf("reading the rules of %q: %w", branch, err)
	case rules == nil:
		return nil, odd("GitHub did not answer with a list of rules")
	case len(rules) >= perPage:
		return nil, odd(fmt.Sprintf("there are %d or more rules; gh mate will not guess about the unread ones", perPage))
	}
	for _, r := range rules {
		if r.Type == "" {
			return nil, odd("a rule has no type")
		}
		if r.Type != "required_status_checks" {
			continue
		}
		var params struct {
			Checks []struct {
				Context     string `json:"context"`
				Integration *int64 `json:"integration_id"`
			} `json:"required_status_checks"`
		}
		if err := json.Unmarshal(r.Parameters, &params); err != nil || params.Checks == nil {
			return nil, odd("a rule of required status checks does not list them")
		}
		for _, ch := range params.Checks {
			if err := add(ch.Context, ch.Integration); err != nil {
				return nil, err
			}
		}
	}

	var out []Required
	for _, name := range slices.Sorted(maps.Keys(apps)) {
		ids := slices.Sorted(maps.Keys(apps[name]))
		// A requirement of a given app already covers the one for any app.
		if len(ids) > 1 && ids[0] == 0 {
			ids = ids[1:]
		}
		for _, id := range ids {
			out = append(out, Required{Context: name, App: id})
		}
	}
	return out, nil
}

// Checks lists the check runs and the commit statuses of a commit. A list that
// is longer than one page is an error: a check that was not read must never
// count as a pass.
func (c *Client) Checks(sha string) ([]Check, error) {
	if !shaPattern.MatchString(sha) {
		return nil, fmt.Errorf("%q is not a full commit hash", sha)
	}
	var runs struct {
		Total int `json:"total_count"`
		Runs  []struct {
			Name       string  `json:"name"`
			Status     string  `json:"status"`
			Conclusion *string `json:"conclusion"`
			App        *struct {
				ID int64 `json:"id"`
			} `json:"app"`
		} `json:"check_runs"`
	}
	if err := c.rest.Get(fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=%d", c.repo, sha, perPage), &runs); err != nil {
		return nil, fmt.Errorf("reading the checks of %s: %w", sha[:12], err)
	}
	var sts struct {
		Total    int `json:"total_count"`
		Statuses []struct {
			Context string `json:"context"`
			State   string `json:"state"`
		} `json:"statuses"`
	}
	if err := c.rest.Get(fmt.Sprintf("repos/%s/commits/%s/status?per_page=%d", c.repo, sha, perPage), &sts); err != nil {
		return nil, fmt.Errorf("reading the statuses of %s: %w", sha[:12], err)
	}
	if runs.Total > len(runs.Runs) || sts.Total > len(sts.Statuses) {
		return nil, fmt.Errorf("commit %s has more than %d checks; gh mate will not guess which ones pass", sha[:12], perPage)
	}
	var out []Check
	for _, r := range runs.Runs {
		ch := Check{Name: r.Name, Done: r.Status == "completed"}
		if r.Conclusion != nil {
			ch.Conclusion = *r.Conclusion
		}
		if r.App != nil {
			ch.App = r.App.ID
		}
		out = append(out, ch)
	}
	for _, s := range sts.Statuses {
		ch := Check{Name: s.Context, Status: true}
		switch s.State {
		case "success":
			ch.Done, ch.Conclusion = true, "success"
		case "failure", "error":
			ch.Done, ch.Conclusion = true, "failure"
		}
		out = append(out, ch)
	}
	return out, nil
}

// Review is one review of a PR; User is empty when the account was deleted.
// Commit is empty unless it is a full 40-digit hash.
type Review struct{ User, State, Commit, Association string }

// Reviews lists the reviews of a PR, oldest first. A full page is an error,
// because an unread review could be a requested change.
func (c *Client) Reviews(number int) ([]Review, error) {
	if number <= 0 {
		return nil, fmt.Errorf("%d is not a valid pull request number", number)
	}
	var list []struct {
		User *struct {
			Login string `json:"login"`
		} `json:"user"`
		State       string `json:"state"`
		CommitID    string `json:"commit_id"`
		Association string `json:"author_association"`
	}
	if err := c.rest.Get(fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=%d", c.repo, number, perPage), &list); err != nil {
		return nil, fmt.Errorf("reading the reviews of #%d: %w", number, err)
	}
	if len(list) >= perPage {
		return nil, fmt.Errorf("pull request #%d has %d or more reviews; gh mate will not guess which ones count", number, perPage)
	}
	out := make([]Review, len(list))
	for i, r := range list {
		out[i].State, out[i].Association = r.State, r.Association
		if shaPattern.MatchString(r.CommitID) {
			out[i].Commit = r.CommitID
		}
		if r.User != nil {
			out[i].User = r.User.Login
		}
	}
	return out, nil
}

// MarkReady takes a draft PR out of draft. The REST API cannot do it, so it is
// the GraphQL mutation; the id goes as a variable, never inside the query text.
func (c *Client) MarkReady(nodeID string) error {
	if !nodeIDPattern.MatchString(nodeID) {
		return fmt.Errorf("%q is not a pull request id gh mate can send", nodeID)
	}
	if c.gql == nil {
		return errors.New("internal error: there is no GraphQL connection")
	}
	var out struct {
		Mark struct {
			PullRequest struct {
				IsDraft *bool `json:"isDraft"`
			} `json:"pullRequest"`
		} `json:"markPullRequestReadyForReview"`
	}
	const q = `mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { pullRequest { isDraft } } }`
	if err := c.gql.Do(q, map[string]interface{}{"id": nodeID}, &out); err != nil {
		return fmt.Errorf("marking the pull request ready for review: %w", err)
	}
	// A missing or null payload leaves this nil: nothing confirmed the change.
	draft := out.Mark.PullRequest.IsDraft
	if draft == nil {
		return errors.New("the API did not confirm that the pull request is ready")
	}
	if *draft {
		return errors.New("the API still reports the pull request as a draft")
	}
	return nil
}

// ClosePullRequest closes an open PR without merging it.
func (c *Client) ClosePullRequest(number int) error {
	if number <= 0 {
		return fmt.Errorf("%d is not a valid pull request number", number)
	}
	var out struct {
		State string `json:"state"`
	}
	if err := c.rest.Patch(fmt.Sprintf("repos/%s/pulls/%d", c.repo, number), strings.NewReader(`{"state":"closed"}`), &out); err != nil {
		return fmt.Errorf("closing pull request #%d: %w", number, err)
	}
	if out.State != "closed" {
		return fmt.Errorf("the API did not confirm that pull request #%d is closed", number)
	}
	return nil
}

// PullRequestsForBranch lists every PR, open or not, whose head is the branch. A
// full page is an error: a PR that was not read could be the open one.
func (c *Client) PullRequestsForBranch(branch string) ([]PullRequest, error) {
	if !validRef(branch) {
		return nil, fmt.Errorf("%q is not a branch name gh mate can look up", branch)
	}
	q := url.Values{"head": {c.owner + ":" + branch}, "state": {"all"}, "per_page": {fmt.Sprint(perPage)}}
	var list []prJSON
	if err := c.rest.Get("repos/"+c.repo+"/pulls?"+q.Encode(), &list); err != nil {
		return nil, fmt.Errorf("listing the pull requests of %q: %w", branch, err)
	}
	if len(list) >= perPage {
		return nil, fmt.Errorf("%q has too many pull requests to tell its state", branch)
	}
	var prs []PullRequest
	for _, p := range list {
		if p.Head.Ref == branch {
			prs = append(prs, p.pr())
		}
	}
	return prs, nil
}

// Contains reports whether head has commit in its history. Both are full
// hashes. Anything GitHub does not clearly answer is an error.
func (c *Client) Contains(head, commit string) (bool, error) {
	if !shaPattern.MatchString(head) || !shaPattern.MatchString(commit) {
		return false, fmt.Errorf("cannot compare %q with %q: not full commit hashes", head, commit)
	}
	if head == commit {
		return true, nil
	}
	var out struct {
		Status string `json:"status"`
	}
	if err := c.rest.Get("repos/"+c.repo+"/compare/"+commit+"..."+head+"?per_page=1", &out); err != nil {
		return false, fmt.Errorf("comparing %s with %s: %w", commit[:12], head[:12], err)
	}
	switch out.Status {
	case "ahead", "identical":
		return true, nil
	case "behind", "diverged":
		return false, nil
	}
	return false, fmt.Errorf("comparing %s with %s: GitHub did not say how they relate", commit[:12], head[:12])
}

// PullCommits returns the subjects of the commits of a PR.
// A full page is an error: a commit that was not read must never count as a pass.
func (c *Client) PullCommits(number int) ([]string, error) {
	if number <= 0 {
		return nil, fmt.Errorf("%d is not a valid pull request number", number)
	}
	var list []struct {
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	if err := c.rest.Get(fmt.Sprintf("repos/%s/pulls/%d/commits?per_page=%d", c.repo, number, perPage), &list); err != nil {
		return nil, fmt.Errorf("reading the commits of #%d: %w", number, err)
	}
	if len(list) >= perPage {
		return nil, fmt.Errorf("pull request #%d has %d or more commits; gh mate will not guess about the unread ones", number, perPage)
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i], _, _ = strings.Cut(e.Commit.Message, "\n")
	}
	return out, nil
}

// CanUseAction reports whether a workflow of this repository can use the action
// held by the repository action: a public one cannot use an action that is not
// public. An action repository this user cannot see is not public.
func (c *Client) CanUseAction(action string) (bool, error) {
	mine, err := c.public(c.repo)
	if err != nil || !mine {
		return err == nil, err
	}
	theirs, err := c.public(action)
	if isNotFound(err) {
		return false, nil
	}
	return theirs, err
}

// public reports whether anyone can see the repository.
func (c *Client) public(repo string) (bool, error) {
	var out struct {
		Visibility string `json:"visibility"`
	}
	if err := c.rest.Get("repos/"+repo, &out); err != nil {
		return false, fmt.Errorf("reading the visibility of %s: %w", repo, err)
	}
	return out.Visibility == "public", nil
}

// ErrProtectionUnavailable means GitHub will not let this user protect branches
// here: the plan does not have it, or admin rights are missing.
var ErrProtectionUnavailable = errors.New("branch protection is not available to you on this repository")

func protectionRefused(err error) bool {
	var httpErr *api.HTTPError
	return errors.As(err, &httpErr) && (httpErr.StatusCode == 404 || forbidden(httpErr))
}

// forbidden is a 403 that is about rights: GitHub also answers a spent rate
// limit with 403, and that says nothing about the repository.
func forbidden(e *api.HTTPError) bool {
	return e.StatusCode == 403 && e.Headers.Get("X-RateLimit-Remaining") != "0"
}

// Protected reports whether the branch already has a protection rule. Any
// answer that is not clearly yes or no is an error, never a "no".
func (c *Client) Protected(branch string) (bool, error) {
	if !validRef(branch) {
		return false, fmt.Errorf("%q is not a branch name gh mate can look up", branch)
	}
	var out struct{}
	err := c.rest.Get("repos/"+c.repo+"/branches/"+branch+"/protection", &out)
	var httpErr *api.HTTPError
	switch {
	case err == nil:
		return true, nil
	case isNotFound(err):
		return false, nil
	case errors.As(err, &httpErr) && forbidden(httpErr):
		return false, ErrProtectionUnavailable
	}
	return false, fmt.Errorf("reading the protection of %q: %w", branch, err)
}

// Passed reports whether the workflow file has ever completed successfully in
// this repository. A workflow GitHub does not know has not.
func (c *Client) Passed(workflow string) (bool, error) {
	if !validRef(workflow) {
		return false, fmt.Errorf("%q is not a workflow gh mate can look up", workflow)
	}
	var out struct {
		Total int `json:"total_count"`
	}
	err := c.rest.Get("repos/"+c.repo+"/actions/workflows/"+workflow+"/runs?status=success&per_page=1", &out)
	if isNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the runs of %q: %w", workflow, err)
	}
	return out.Total > 0, nil
}

// Protect requires a pull request on the branch, for administrators too, and
// the check when one is given. It REPLACES the whole rule, so it is only for a
// branch that Protected says has none.
func (c *Client) Protect(branch, check string) error {
	if !validRef(branch) {
		return fmt.Errorf("%q is not a branch name gh mate can protect", branch)
	}
	var checks any
	if check != "" {
		checks = map[string]any{"strict": false, "contexts": []string{check}}
	}
	body, err := json.Marshal(map[string]any{
		"required_status_checks":        checks,
		"enforce_admins":                true,
		"required_pull_request_reviews": map[string]any{"required_approving_review_count": 0},
		"restrictions":                  nil,
		"allow_force_pushes":            false,
		"allow_deletions":               false,
	})
	if err != nil {
		return err
	}
	var out struct{}
	err = c.rest.Put("repos/"+c.repo+"/branches/"+branch+"/protection", bytes.NewReader(body), &out)
	if protectionRefused(err) {
		return ErrProtectionUnavailable
	}
	if err != nil {
		return fmt.Errorf("protecting %q: %w", branch, err)
	}
	return nil
}

// maxFiles is where GitHub stops listing the files of a PR, without saying so.
const maxFiles = 3000

// PullFiles returns the paths a PR touches, with both names of a renamed file.
// A list that cannot be read whole is an error, never a shorter list.
func (c *Client) PullFiles(number int) ([]string, error) {
	if number <= 0 {
		return nil, fmt.Errorf("%d is not a valid pull request number", number)
	}
	var out []string
	for page := 1; page <= maxFiles/perPage; page++ {
		var list []struct {
			Filename string `json:"filename"`
			Previous string `json:"previous_filename"`
		}
		if err := c.rest.Get(fmt.Sprintf("repos/%s/pulls/%d/files?per_page=%d&page=%d", c.repo, number, perPage, page), &list); err != nil {
			return nil, fmt.Errorf("reading the files of #%d: %w", number, err)
		}
		if list == nil || len(list) > perPage {
			return nil, fmt.Errorf("reading the files of #%d: GitHub did not answer with a page of files", number)
		}
		for _, f := range list {
			if f.Filename == "" {
				return nil, fmt.Errorf("reading the files of #%d: a file has no name", number)
			}
			out = append(out, f.Filename)
			if f.Previous != "" {
				out = append(out, f.Previous)
			}
		}
		if len(list) < perPage {
			return out, nil
		}
	}
	return nil, fmt.Errorf("pull request #%d has %d or more files; GitHub does not list them all", number, maxFiles)
}

// maxOpenPages bounds the listing of open PRs.
const maxOpenPages = 10

// OpenPullRequests lists every open PR of the repository. More than can be read
// is an error, never a silently shorter list.
func (c *Client) OpenPullRequests() ([]PullRequest, error) {
	var prs []PullRequest
	for page := 1; page <= maxOpenPages; page++ {
		q := url.Values{"state": {"open"}, "per_page": {fmt.Sprint(perPage)}, "page": {fmt.Sprint(page)}}
		var list []prJSON
		if err := c.rest.Get("repos/"+c.repo+"/pulls?"+q.Encode(), &list); err != nil {
			return nil, fmt.Errorf("listing the open pull requests: %w", err)
		}
		if list == nil {
			return nil, errors.New("listing the open pull requests: GitHub did not answer with a list")
		}
		for _, p := range list {
			if p.Number <= 0 {
				return nil, errors.New("listing the open pull requests: one of them has no number")
			}
			prs = append(prs, p.pr())
		}
		if len(list) < perPage {
			return prs, nil
		}
	}
	return nil, fmt.Errorf("the repository has %d or more open pull requests; gh mate will not list only part of them", maxOpenPages*perPage)
}
