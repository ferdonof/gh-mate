// Package commitmsg is the one rule for commit subjects and PR titles. The
// commit-msg hook and gh flow check both use it, so they cannot disagree.
package commitmsg

import (
	"regexp"
	"strings"
)

// Types are the accepted Conventional Commits types.
const Types = "feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert"

var header = regexp.MustCompile(`^(` + Types + `)(\([A-Za-z0-9._/-]+\))?!?: \S`)

// generated are the subjects git writes by itself.
var generated = []string{"Merge ", `Revert "`, `Reapply "`, "fixup! ", "squash! ", "amend! "}

// Type returns the Conventional Commits type of a subject.
func Type(subject string) (string, bool) {
	m := header.FindStringSubmatch(subject)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// Valid reports whether a commit subject is accepted.
func Valid(subject string) bool {
	for _, prefix := range generated {
		if strings.HasPrefix(subject, prefix) {
			return true
		}
	}
	_, ok := Type(subject)
	return ok
}

// Subject is the first line of a commit message file that is not a comment.
func Subject(message []byte) string {
	for _, line := range strings.Split(string(message), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return ""
}
