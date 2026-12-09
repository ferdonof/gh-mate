package cmd

import (
	"io"

	"gh-mate/internal/ghapi"
)

// tagSchema is the version of the JSON that tag --json prints. Adding a key does
// not change it; renaming or removing one does.
const tagSchema = 1

// What a dry run of tag can still have to do, in the order the steps run.
const (
	stepTag           = "tag"
	stepGitHubRelease = "github_release"
	stepSyncPR        = "sync_pr"
)

// tagResult is what tagRelease did, step by step, so that it can be told even
// when a later step fails. Release is "created" or "existed" once known.
type tagResult struct {
	Tag        string
	TagCreated bool
	// TagExists is set once the tag is on the merge commit, created now or before.
	TagExists bool
	Release   string
	SyncPR    *ghapi.PullRequest
	// Pending is what a dry run would still do; empty after a real run.
	Pending []string
	// ByHand is set for a hotfix on a support line: no sync PR is opened, so taking
	// the fix to develop and main is up to the user.
	ByHand bool
}

// changed says whether the run wrote anything, which is what makes a failed run
// worth a document.
func (r tagResult) changed() bool { return r.TagCreated || r.Release == "created" }

// tagJSON is the document of tag --json. A key never disappears: what was not
// done is false or null, and the lists are empty, never null.
type tagJSON struct {
	Schema      int       `json:"schema"`
	DryRun      bool      `json:"dry_run"`
	PullRequest tagJSONPR `json:"pull_request"`
	Tag         string    `json:"tag"`
	TagCreated  bool      `json:"tag_created"`
	// GitHubRelease is "created" or "existed"; null when it was not reached or,
	// in a dry run, is still to be created.
	GitHubRelease *string      `json:"github_release"`
	SyncPR        *tagJSONSync `json:"sync_pr"`
	SyncByHand    bool         `json:"sync_by_hand"`
	Pending       []string     `json:"pending"`
	Warnings      []string     `json:"warnings"`
}

type tagJSONPR struct {
	Number int    `json:"number"`
	Head   string `json:"head"`
	Base   string `json:"base"`
	URL    string `json:"url"`
}

type tagJSONSync struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Merged bool   `json:"merged"`
}

func newTagJSON(pr tagJSONPR) tagJSON {
	return tagJSON{Schema: tagSchema, PullRequest: pr, Pending: []string{}, Warnings: []string{}}
}

// fill copies what the run did into the document.
func (d *tagJSON) fill(r tagResult) {
	d.Tag, d.TagCreated, d.SyncByHand = r.Tag, r.TagCreated, r.ByHand
	if r.Release != "" {
		release := r.Release
		d.GitHubRelease = &release
	}
	if r.SyncPR != nil {
		d.SyncPR = &tagJSONSync{Number: r.SyncPR.Number, URL: r.SyncPR.URL, Merged: r.SyncPR.Merged}
	}
	d.Pending = append([]string{}, r.Pending...)
}

// renderTagJSON writes the document. What comes from outside goes through
// Sanitize first: encoding/json leaves some control characters as they are.
func renderTagJSON(out io.Writer, doc tagJSON) error {
	doc.PullRequest.Head, doc.PullRequest.Base, doc.PullRequest.URL = Sanitize(doc.PullRequest.Head), Sanitize(doc.PullRequest.Base), Sanitize(doc.PullRequest.URL)
	doc.Tag = Sanitize(doc.Tag)
	if doc.SyncPR != nil {
		doc.SyncPR = &tagJSONSync{Number: doc.SyncPR.Number, URL: Sanitize(doc.SyncPR.URL), Merged: doc.SyncPR.Merged}
	}
	doc.Warnings = cleanAll(doc.Warnings)
	return writeJSON(out, doc)
}
