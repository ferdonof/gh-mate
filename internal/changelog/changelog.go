// Package changelog builds and reads CHANGELOG.md sections. It is pure. Branch
// names are written by people, so every one is reduced to one clean line before
// it is written into a file that is committed.
package changelog

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxName bounds the branch name of one line.
const MaxName = 150

// Entry is one merged PR.
type Entry struct {
	Number int
	Head   string // head branch of the PR, "feature/proj-31-login"
}

// clean makes a name a single printable line.
func clean(t string) string {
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
	if utf8.RuneCountInString(s) > MaxName {
		s = string([]rune(s)[:MaxName]) + "..."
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
	name := clean(e.Head)
	if name == "" {
		name = "(unknown branch)"
	}
	return fmt.Sprintf("- %s (#%d)", name, e.Number)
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
		fmt.Fprintf(&b, "\n_No pull requests since %s._\n", clean(previous))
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

// Insert puts a section above the other versions, below the title and whatever
// introduces the file, so the newest version comes first.
func Insert(doc, section string) string {
	switch {
	case strings.TrimSpace(doc) == "":
		return title + section
	case strings.HasPrefix(doc, "# Changelog"):
		rest := strings.TrimLeft(strings.TrimPrefix(doc, "# Changelog"), "\n")
		switch at := strings.Index("\n"+rest, "\n## "); {
		case rest == "":
			return title + section
		case at < 0: // only an introduction
			return title + strings.TrimRight(rest, "\n") + "\n\n" + section
		default:
			return title + rest[:at] + section + "\n" + rest[at:]
		}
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

// Concerns reports whether a PR that touches files belongs in the changelog of
// the service: it touches its folder, or no declared folder at all. A service
// with no declared folder gets every PR. paths maps each service to its folder.
func Concerns(paths map[string]string, service string, files []string) bool {
	own, declared := paths[service]
	if !declared {
		return true
	}
	other := false
	for _, f := range files {
		if inside(f, own) {
			return true
		}
		for _, folder := range paths {
			other = other || inside(f, folder)
		}
	}
	return !other
}

// inside also takes the folder itself, which is how a submodule shows up.
func inside(file, folder string) bool {
	return file == folder || strings.HasPrefix(file, folder+"/")
}
