package cmd

import (
	"encoding/json"
	"io"

	"gh-mate/internal/ghapi"
)

// readySchema is the version of the JSON that ready --json prints. Adding a key
// does not change it; renaming or removing one does.
const readySchema = 1

// What ready did, as ready --json says it.
const (
	readyMarked    = "marked_ready"
	readyAlready   = "already_ready"
	readyWouldMark = "would_mark_ready"
)

// readyJSON is the document of ready --json. A key never disappears.
type readyJSON struct {
	Schema      int         `json:"schema"`
	PullRequest readyJSONPR `json:"pull_request"`
	Action      string      `json:"action"`
	// Ready says whether the PR is out of draft once the command is done: false
	// after a dry run, which changes nothing.
	Ready bool `json:"ready"`
}

type readyJSONPR struct {
	Number int    `json:"number"`
	Head   string `json:"head"`
	Base   string `json:"base"`
	URL    string `json:"url"`
}

// renderReadyJSON writes the document. What comes from outside goes through
// Sanitize first, as in status --json: encoding/json leaves some control
// characters as they are.
func renderReadyJSON(out io.Writer, pr ghapi.PullRequest, action string) error {
	doc := readyJSON{
		Schema:      readySchema,
		PullRequest: readyJSONPR{Number: pr.Number, Head: Sanitize(pr.Head), Base: Sanitize(pr.Base), URL: Sanitize(pr.URL)},
		Action:      action,
		Ready:       action != readyWouldMark,
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
