package cmd

import (
	"encoding/json"
	"io"
)

// statusSchema is the version of the JSON that status --json prints. Adding a key
// does not change it; renaming or removing one does.
const statusSchema = 1

// statusJSON is the document of status --json. A key never disappears: a part
// that is unknown is null, and the lists are empty, never null.
type statusJSON struct {
	Schema      int           `json:"schema"`
	Branch      jsonBranch    `json:"branch"`
	PullRequest *jsonPR       `json:"pull_request"`
	Checks      *jsonChecks   `json:"checks"`
	Review      *jsonReview   `json:"review"`
	Position    *jsonPosition `json:"position"`
	Tag         *jsonTag      `json:"tag"`
	Warnings    []string      `json:"warnings"`
}

type jsonBranch struct {
	Name   string  `json:"name"`
	Type   string  `json:"type"`
	Base   *string `json:"base"`
	Target *string `json:"target"`
}

type jsonPR struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	URL    string `json:"url"`
	Base   string `json:"base"`
}

type jsonCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type jsonChecks struct {
	Passed  int         `json:"passed"`
	Failed  int         `json:"failed"`
	Running int         `json:"running"`
	Items   []jsonCheck `json:"items"`
	Missing []string    `json:"missing"`
}

type jsonReview struct {
	Approvals          int      `json:"approvals"`
	ChangesRequestedBy []string `json:"changes_requested_by"`
}

type jsonPosition struct {
	Ahead  int `json:"ahead"`
	Behind int `json:"behind"`
}

type jsonTag struct {
	Name   string `json:"name"`
	Exists bool   `json:"exists"`
}

// toJSON turns the report into the document. Everything that comes from outside
// (branch, check names, logins, URLs, messages) goes through Sanitize first, so
// no control character reaches a terminal that shows the document; the encoder
// then does the quoting.
func (r statusReport) toJSON() statusJSON {
	doc := statusJSON{
		Schema:   statusSchema,
		Branch:   jsonBranch{Name: Sanitize(r.Branch), Type: r.Kind},
		Warnings: []string{},
	}
	if r.Base != "" {
		base := Sanitize(r.Base)
		doc.Branch.Base = &base
	}
	if r.Target != "" {
		target := r.Target
		doc.Branch.Target = &target
	}
	if r.PR != nil {
		doc.PullRequest = &jsonPR{Number: r.PR.Number, State: r.PR.State, URL: Sanitize(r.PR.URL), Base: Sanitize(r.PR.Base)}
	}
	if c := r.Checks; c != nil {
		out := &jsonChecks{Passed: c.Passed, Failed: c.Failed, Running: c.Running, Items: []jsonCheck{}, Missing: []string{}}
		for _, it := range c.Items {
			out.Items = append(out.Items, jsonCheck{Name: Sanitize(it.Name), State: Sanitize(it.State)})
		}
		for _, m := range c.Missing {
			out.Missing = append(out.Missing, Sanitize(m))
		}
		doc.Checks = out
	}
	if rv := r.Review; rv != nil {
		out := &jsonReview{Approvals: rv.Approvals, ChangesRequestedBy: []string{}}
		for _, u := range rv.ChangedBy {
			out.ChangesRequestedBy = append(out.ChangesRequestedBy, Sanitize(u))
		}
		doc.Review = out
	}
	if p := r.Position; p != nil {
		doc.Position = &jsonPosition{Ahead: p.Ahead, Behind: p.Behind}
	}
	if t := r.Tag; t != nil {
		doc.Tag = &jsonTag{Name: Sanitize(t.Name), Exists: t.Exists}
	}
	for _, w := range r.Warnings {
		doc.Warnings = append(doc.Warnings, Sanitize(w))
	}
	return doc
}

// renderStatusJSON writes the document, and the notes for stderr.
func renderStatusJSON(out, warn io.Writer, r statusReport) error {
	for _, n := range r.Notes {
		if _, err := io.WriteString(warn, n+"\n"); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(r.toJSON())
}
