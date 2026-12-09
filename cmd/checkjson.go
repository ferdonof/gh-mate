package cmd

import (
	"encoding/json"
	"io"

	"gh-mate/internal/check"
	"gh-mate/internal/ghapi"
)

// checkSchema is the version of the JSON that check --json prints. Adding a key
// does not change it; renaming or removing one does.
const checkSchema = 1

// checkJSON is the document of check --json. A key never disappears and the list
// is empty, never null.
type checkJSON struct {
	Schema      int             `json:"schema"`
	PullRequest checkJSONPR     `json:"pull_request"`
	OK          bool            `json:"ok"`
	Violations  []checkJSONRule `json:"violations"`
}

type checkJSONPR struct {
	Number int    `json:"number"`
	Head   string `json:"head"`
	Base   string `json:"base"`
}

type checkJSONRule struct {
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// renderCheckJSON writes the document. What comes from outside (branch names and
// the messages, which quote titles and commits) goes through Sanitize first, as
// in status --json: encoding/json leaves some control characters as they are.
func renderCheckJSON(out io.Writer, pr ghapi.PullRequest, violations []check.Violation) error {
	doc := checkJSON{
		Schema:      checkSchema,
		PullRequest: checkJSONPR{Number: pr.Number, Head: Sanitize(pr.Head), Base: Sanitize(pr.Base)},
		OK:          len(violations) == 0,
		Violations:  []checkJSONRule{},
	}
	for _, v := range violations {
		doc.Violations = append(doc.Violations, checkJSONRule{Rule: Sanitize(v.Rule), Message: Sanitize(v.Message)})
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
