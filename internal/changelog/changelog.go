// Package changelog builds and reads CHANGELOG.md sections. It is pure. PR
// titles are written by people, so every title is reduced to one clean line
// before it is written into a file that is committed.
package changelog

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gh-flow/internal/model"
)

// MaxTitle bounds the title of one line.
const MaxTitle = 150

// Entry is one merged PR.
type Entry struct {
	Number int
	Title  string
	Head   string // head branch of the PR, "feature/proj-31-login"
}

var conventional = regexp.MustCompile(`^[A-Za-z]+(\([^)]*\))?!?:\s*`)

// cleanTitle makes a title a single printable line without its conventional
// commit prefix, which the group and the Jira key already say.
func cleanTitle(t string) string {
	var b strings.Builder
	for _, r := range t {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case unicode.IsControl(r) || r == utf8.RuneError:
		default:
			b.WriteRune(r)
		}
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	s = conventional.ReplaceAllString(s, "")
	if utf8.RuneCountInString(s) > MaxTitle {
		s = string([]rune(s)[:MaxTitle]) + "..."
	}
	return s
}

func group(head string) string {
	kind, _, _ := strings.Cut(head, "/")
	switch kind {
	case "feature":
		return "Features"
	case "bugfix", "hotfix":
		return "Fixes"
	}
	return "Other"
}

func line(e Entry) string {
	title := cleanTitle(e.Title)
	if title == "" {
		title = "(no title)"
	}
	if _, name, ok := strings.Cut(e.Head, "/"); ok {
		if key, ok := model.JiraKey(name); ok {
			return fmt.Sprintf("- %s: %s (#%d)", key, title, e.Number)
		}
	}
	return fmt.Sprintf("- %s (#%d)", title, e.Number)
}

func heading(service, version string) string {
	if service == "" {
		return "## " + version + " - "
	}
	return "## " + service + " " + version + " - "
}

// Section renders the section of one version. previous names the tag the
// changes are counted from.
func Section(service, version, date, previous string, entries []Entry) string {
	var b strings.Builder
	b.WriteString(heading(service, version) + date + "\n")
	if len(entries) == 0 {
		fmt.Fprintf(&b, "\n_No pull requests since %s._\n", cleanTitle(previous))
		return b.String()
	}
	sorted := append([]Entry(nil), entries...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Number < sorted[j].Number })
	for _, g := range []string{"Features", "Fixes", "Other"} {
		var lines []string
		for _, e := range sorted {
			if group(e.Head) == g {
				lines = append(lines, line(e))
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n### %s\n%s\n", g, strings.Join(lines, "\n"))
		}
	}
	return b.String()
}

const title = "# Changelog\n\n"

// Insert puts a section at the top of the document, below its title, so the
// newest version comes first.
func Insert(doc, section string) string {
	switch {
	case strings.TrimSpace(doc) == "":
		return title + section
	case strings.HasPrefix(doc, "# Changelog"):
		rest := strings.TrimLeft(strings.TrimPrefix(doc, "# Changelog"), "\n")
		if rest == "" {
			return title + section
		}
		return title + section + "\n" + rest
	}
	return title + section + "\n" + doc
}

func findSection(doc, service, version string) (start int, ok bool) {
	h := heading(service, version)
	pos := 0
	for _, l := range strings.SplitAfter(doc, "\n") {
		if strings.HasPrefix(l, h) {
			return pos, true
		}
		pos += len(l)
	}
	return 0, false
}

// Has reports whether the document already has the section of a version.
func Has(doc, service, version string) bool {
	_, ok := findSection(doc, service, version)
	return ok
}

// Extract returns the body of the section of a version, without its heading.
func Extract(doc, service, version string) (string, bool) {
	start, ok := findSection(doc, service, version)
	if !ok {
		return "", false
	}
	lines := strings.Split(doc[start:], "\n")[1:]
	var body []string
	for _, l := range lines {
		if strings.HasPrefix(l, "## ") {
			break
		}
		body = append(body, l)
	}
	return strings.TrimSpace(strings.Join(body, "\n")), true
}
