package cmd

import "io"

// cleanupSchema is the version of the JSON that cleanup --json prints. Adding a
// key does not change it; renaming or removing one does.
const cleanupSchema = 1

// cleanupJSON is the document of cleanup --json. A key never disappears and a
// list is empty, never null.
type cleanupJSON struct {
	Schema int  `json:"schema"`
	DryRun bool `json:"dry_run"`
	// Branches are the ones whose work is in a finished PR: deleted, or to be
	// deleted when it was a dry run or the delete failed.
	Branches []cleanupJSONBranch `json:"branches"`
	Kept     []cleanupJSONKept   `json:"kept"`
	Warnings []string            `json:"warnings"`
}

type cleanupJSONBranch struct {
	Branch      string `json:"branch"`
	PullRequest int    `json:"pull_request"`
	State       string `json:"state"` // merged or closed
	Deleted     bool   `json:"deleted"`
}

type cleanupJSONKept struct {
	Branch string `json:"branch"`
	Reason string `json:"reason"`
}

func newCleanupJSON(dry bool) cleanupJSON {
	return cleanupJSON{Schema: cleanupSchema, DryRun: dry, Branches: []cleanupJSONBranch{}, Kept: []cleanupJSONKept{}, Warnings: []string{}}
}

// renderCleanupJSON writes the document. What comes from outside goes through
// Sanitize first: encoding/json leaves some control characters as they are.
func renderCleanupJSON(out io.Writer, doc cleanupJSON) error {
	for i := range doc.Branches {
		doc.Branches[i].Branch = Sanitize(doc.Branches[i].Branch)
	}
	for i := range doc.Kept {
		doc.Kept[i] = cleanupJSONKept{Branch: Sanitize(doc.Kept[i].Branch), Reason: Sanitize(doc.Kept[i].Reason)}
	}
	doc.Warnings = cleanAll(doc.Warnings)
	return writeJSON(out, doc)
}
