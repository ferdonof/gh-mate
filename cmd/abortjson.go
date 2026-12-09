package cmd

import "io"

// abortSchema is the version of the JSON that abort --json prints. Adding a key
// does not change it; renaming or removing one does.
const abortSchema = 1

// abortJSON is the document of abort --json. A key never disappears: the PR is
// null when the branch had none open, what was not done is false, and the list is
// empty, never null.
type abortJSON struct {
	Schema      int          `json:"schema"`
	DryRun      bool         `json:"dry_run"`
	Branch      string       `json:"branch"`
	Base        string       `json:"base"`
	PullRequest *abortJSONPR `json:"pull_request"`
	PRClosed    bool         `json:"pr_closed"`
	// UnpushedCommits is how many commits of the branch were never pushed and are
	// lost with it.
	UnpushedCommits     int      `json:"unpushed_commits"`
	RemoteBranchDeleted bool     `json:"remote_branch_deleted"`
	LocalBranchDeleted  bool     `json:"local_branch_deleted"`
	Warnings            []string `json:"warnings"`
}

type abortJSONPR struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

func newAbortJSON(branch, base string) abortJSON {
	return abortJSON{Schema: abortSchema, Branch: branch, Base: base, Warnings: []string{}}
}

// renderAbortJSON writes the document. What comes from outside goes through
// Sanitize first: encoding/json leaves some control characters as they are.
func renderAbortJSON(out io.Writer, doc abortJSON) error {
	doc.Branch, doc.Base = Sanitize(doc.Branch), Sanitize(doc.Base)
	if doc.PullRequest != nil {
		doc.PullRequest = &abortJSONPR{Number: doc.PullRequest.Number, URL: Sanitize(doc.PullRequest.URL)}
	}
	doc.Warnings = cleanAll(doc.Warnings)
	return writeJSON(out, doc)
}
