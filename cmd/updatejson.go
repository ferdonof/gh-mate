package cmd

import "io"

// updateSchema is the version of the JSON that update --json prints. Adding a key
// does not change it; renaming or removing one does.
const updateSchema = 1

// What update did, as update --json says it.
const (
	updateUpToDate    = "up_to_date"
	updateRebased     = "rebased"
	updateMerged      = "merged"
	updateWouldRebase = "would_rebase"
	updateWouldMerge  = "would_merge"
)

// updateJSON is the document of update --json. A key never disappears. A conflict
// is not a document: it is an error that says how to go on.
type updateJSON struct {
	Schema int    `json:"schema"`
	DryRun bool   `json:"dry_run"`
	Branch string `json:"branch"`
	Target string `json:"target"`
	Action string `json:"action"`
	// Unpushed says that the branch has commits origin does not have, which a
	// plain git push sends.
	Unpushed bool     `json:"unpushed"`
	Warnings []string `json:"warnings"`
}

func newUpdateJSON(branch, target string) updateJSON {
	return updateJSON{Schema: updateSchema, Branch: branch, Target: target, Warnings: []string{}}
}

// renderUpdateJSON writes the document. What comes from outside goes through
// Sanitize first: encoding/json leaves some control characters as they are.
func renderUpdateJSON(out io.Writer, doc updateJSON) error {
	doc.Branch, doc.Target = Sanitize(doc.Branch), Sanitize(doc.Target)
	doc.Warnings = cleanAll(doc.Warnings)
	return writeJSON(out, doc)
}
