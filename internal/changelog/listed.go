package changelog

import (
	"slices"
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

// Drop takes the PR out of the sections of a version. A section as gh mate writes
// it for one hotfix goes whole; from any other only the line of the PR does.
// Text below it, such as the introduction of the file, is never touched.
func Drop(doc, service, version string, e Entry) string {
	in := strings.SplitAfter(doc, "\n")
	blank := func(i int) bool { return i >= len(in) || strings.TrimSpace(in[i]) == "" }
	var out []string
	inside := false
	for i := 0; i < len(in); i++ {
		l := in[i]
		if strings.HasPrefix(l, "## ") {
			inside = strings.HasPrefix(l, heading(service, version))
			own := inside && i+3 < len(in) && blank(i+1) && strings.TrimSpace(in[i+2]) == "### Fixes" &&
				lists(in[i+3], e) && blank(i+4)
			if own {
				for i += 3; i+1 < len(in) && blank(i+1); i++ {
				}
				inside = false
				continue
			}
		}
		if inside && lists(l, e) {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(slices.Clip(out), "")
}
