package changelog

import (
	"fmt"
	"strings"
)

func lists(line string, number int) bool {
	line = strings.TrimRight(line, " \r\n")
	return strings.HasPrefix(line, "- ") && strings.HasSuffix(line, fmt.Sprintf("(#%d)", number))
}

// Listed is the versions of the service whose section lists the PR.
func Listed(doc, service string, number int) []string {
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
		if current != "" && lists(l, number) {
			out = append(out, current)
			current = ""
		}
	}
	return out
}

// Drop takes the PR out of the section of a version, and the whole section when
// nothing else is listed in it.
func Drop(doc, service, version string, number int) string {
	start, ok := findSection(doc, service, version)
	if !ok {
		return doc
	}
	end := len(doc)
	if next := strings.Index(doc[start:], "\n## "); next >= 0 {
		end = start + next + 1
	}
	var kept strings.Builder
	entries := false
	for _, l := range strings.SplitAfter(doc[start:end], "\n") {
		if lists(l, number) {
			continue
		}
		entries = entries || strings.HasPrefix(l, "- ")
		kept.WriteString(l)
	}
	if !entries {
		return doc[:start] + doc[end:]
	}
	return doc[:start] + kept.String() + doc[end:]
}
