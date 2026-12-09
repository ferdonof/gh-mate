package cmd

import "io"

// startSchema is the version of the JSON that start --json prints. Adding a key
// does not change it; renaming or removing one does.
const startSchema = 1

// startJSON is the document of start --json. A key never disappears: what does
// not apply is null (the version of a feature, the PR of --branch-only) or false,
// and the list is empty, never null.
type startJSON struct {
	Schema     int    `json:"schema"`
	DryRun     bool   `json:"dry_run"`
	Kind       string `json:"kind"`
	Branch     string `json:"branch"`
	Base       string `json:"base"`
	Target     string `json:"target"`
	BranchOnly bool   `json:"branch_only"`
	// Resumed says that the branch already existed; null in a dry run, which does
	// not touch it.
	Resumed *bool `json:"resumed"`
	// PullRequest is null with --branch-only, in a dry run and when it could not
	// be opened.
	PullRequest *startJSONPR `json:"pull_request"`
	// The fields of a release or a hotfix.
	Version     *string  `json:"version"`
	PreviousTag *string  `json:"previous_tag"`
	Service     *string  `json:"service"`
	AutoReason  *string  `json:"auto_reason"`
	Warnings    []string `json:"warnings"`
}

type startJSONPR struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	Draft   bool   `json:"draft"`
	Created bool   `json:"created"`
}

func newStartJSON(kind, branch, base, target string) startJSON {
	return startJSON{Schema: startSchema, Kind: kind, Branch: branch, Base: base, Target: target, Warnings: []string{}}
}

// nullable is a pointer to s, or nil when there is nothing to say.
func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func cleanPtr(s *string) *string {
	if s == nil {
		return nil
	}
	c := Sanitize(*s)
	return &c
}

// renderStartJSON writes the document. What comes from outside goes through
// Sanitize first: encoding/json leaves some control characters as they are.
func renderStartJSON(out io.Writer, doc startJSON) error {
	doc.Kind, doc.Branch, doc.Base, doc.Target = Sanitize(doc.Kind), Sanitize(doc.Branch), Sanitize(doc.Base), Sanitize(doc.Target)
	if doc.PullRequest != nil {
		pr := *doc.PullRequest
		pr.URL = Sanitize(pr.URL)
		doc.PullRequest = &pr
	}
	doc.Version, doc.PreviousTag, doc.Service, doc.AutoReason = cleanPtr(doc.Version), cleanPtr(doc.PreviousTag), cleanPtr(doc.Service), cleanPtr(doc.AutoReason)
	doc.Warnings = cleanAll(doc.Warnings)
	return writeJSON(out, doc)
}
