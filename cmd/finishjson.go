package cmd

import (
	"encoding/json"
	"io"
	"strings"

	"gh-mate/internal/ghapi"
)

// finishSchema is the version of the JSON that finish --json prints. Adding a
// key does not change it; renaming or removing one does.
const finishSchema = 1

// finishJSON is the document of finish --json. A key never disappears: what does
// not apply is null (the level and the tag) or false, and the list is empty,
// never null.
type finishJSON struct {
	Schema      int          `json:"schema"`
	PullRequest finishJSONPR `json:"pull_request"`
	// Merged is false for a dry run, which changes nothing.
	Merged      bool   `json:"merged"`
	DryRun      bool   `json:"dry_run"`
	MergeMethod string `json:"merge_method"`
	// ReleaseImpact is what the merge does to the version of the next release.
	ReleaseImpact       finishJSONImpact `json:"release_impact"`
	RemoteBranchDeleted bool             `json:"remote_branch_deleted"`
	// Tag is the tag of a release or a hotfix once it exists; null otherwise.
	Tag      *string         `json:"tag"`
	Local    finishJSONLocal `json:"local"`
	Warnings []string        `json:"warnings"`
}

type finishJSONPR struct {
	Number int    `json:"number"`
	Head   string `json:"head"`
	Base   string `json:"base"`
	URL    string `json:"url"`
}

type finishJSONImpact struct {
	// Level is major, minor, patch or none; null for a release or a hotfix PR,
	// which do not take part in the decision.
	Level        *string `json:"level"`
	LabelWritten bool    `json:"label_written"`
}

type finishJSONLocal struct {
	OnTarget      bool `json:"on_target"`
	BranchDeleted bool `json:"branch_deleted"`
}

func newFinishJSON(pr ghapi.PullRequest, method string) finishJSON {
	return finishJSON{
		Schema:      finishSchema,
		PullRequest: finishJSONPR{Number: pr.Number, Head: pr.Head, Base: pr.Base, URL: pr.URL},
		MergeMethod: method,
		Warnings:    []string{},
	}
}

// renderFinishJSON writes the document. What comes from outside (names, the URL
// and the warnings, which quote git and the API) goes through Sanitize first, as
// in status --json: encoding/json leaves some control characters as they are.
func renderFinishJSON(out io.Writer, doc finishJSON) error {
	doc.PullRequest.Head, doc.PullRequest.Base, doc.PullRequest.URL = Sanitize(doc.PullRequest.Head), Sanitize(doc.PullRequest.Base), Sanitize(doc.PullRequest.URL)
	doc.MergeMethod = Sanitize(doc.MergeMethod)
	warnings := make([]string, len(doc.Warnings))
	for i, w := range doc.Warnings {
		warnings[i] = Sanitize(w)
	}
	doc.Warnings = warnings
	if doc.Tag != nil {
		tag := Sanitize(*doc.Tag)
		doc.Tag = &tag
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// warningLog passes what is written to it on and keeps each warning, without its
// "warning: " prefix and on one line, for the document.
type warningLog struct {
	to    io.Writer
	lines []string
}

func (w *warningLog) Write(p []byte) (int, error) {
	// One write is one warning, and git may put several lines in it.
	if line := strings.Join(strings.Fields(strings.TrimPrefix(strings.TrimSpace(string(p)), "warning: ")), " "); line != "" {
		w.lines = append(w.lines, line)
	}
	return w.to.Write(p)
}

// oneLine is an error as a single sanitized line, for the warnings of a document.
func oneLine(err error) string {
	return strings.Join(strings.Fields(SanitizeError(err.Error())), " ")
}

// writeJSON writes one indented document.
func writeJSON(out io.Writer, doc any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// cleanAll runs Sanitize over every string of a list; the list is never nil.
func cleanAll(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = Sanitize(s)
	}
	return out
}
