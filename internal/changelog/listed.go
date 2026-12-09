package changelog

import (
	"strings"
)

// lists reports whether l is the line gh mate writes for the PR. The whole line
// counts: a repository that came from elsewhere may reuse the number.
func lists(l string, e Entry) bool { return strings.TrimRight(l, " \r\n") == line(e) }

// Listed is the versions of the service whose section lists the PR.
func Listed(doc, service string, e Entry) []string {
	var out []string
	current := "" // the version of the section being read, "" for another service
	for _, l := range strings.Split(doc, "\n") {
		if rest, ok := strings.CutPrefix(l, "## "); ok {
			current = ""
			if service != "" {
				if rest, ok = strings.CutPrefix(rest, service+" "); !ok {
					continue
				}
			}
			if v, _, dated := strings.Cut(rest, " - "); dated && !strings.Contains(v, " ") {
				current = v
			}
			continue
		}
		if current != "" && lists(l, e) {
			out = append(out, current)
			current = ""
		}
	}
	return out
}

// Drop takes the PR out of the sections of a version. A section that holds just
// what gh mate writes for one hotfix goes whole, and so does one that is left
// with nothing but headings; from any other only the line of the PR does, so
// that text added to it stays under its version.
func Drop(doc, service, version string, e Entry) string {
	in := strings.SplitAfter(doc, "\n")
	blank := func(i int) bool { return i >= len(in) || strings.TrimSpace(in[i]) == "" }
	var out []string
	inside, dropped := false, false
	start := 0 // where the section being read begins in out
	// closeSection takes out a section the PR left with only headings.
	closeSection := func() {
		if inside && dropped && onlyHeadings(out[start:]) {
			out = out[:start]
		}
		inside, dropped = false, false
	}
	for i := 0; i < len(in); i++ {
		l := in[i]
		if strings.HasPrefix(l, "## ") {
			closeSection()
			inside = strings.HasPrefix(l, heading(service, version))
			start = len(out)
			if inside && i+3 < len(in) && blank(i+1) && strings.TrimSpace(in[i+2]) == "### Fixes" && lists(in[i+3], e) {
				end := i + 4
				for end < len(in) && blank(end) {
					end++
				}
				// Nothing else before the next version or the end of the file.
				if end == len(in) || strings.HasPrefix(in[end], "## ") {
					i, inside = end-1, false
					continue
				}
			}
		}
		if inside && lists(l, e) {
			dropped = true
			continue
		}
		out = append(out, l)
	}
	closeSection()
	return strings.Join(out, "")
}

// onlyHeadings says whether the lines hold nothing but headings and blanks.
func onlyHeadings(lines []string) bool {
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if rest := strings.TrimLeft(t, "#"); t != "" && (rest == t || !strings.HasPrefix(rest, " ")) {
			return false
		}
	}
	return true
}
