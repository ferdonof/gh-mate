// Package model holds the fixed Gitflow model of gh flow: the branch types,
// where each one branches from and merges into, and the naming rules.
// Nothing here is configurable per repository.
package model

import (
	"fmt"
	"regexp"
)

// Symbolic branch names used in the table. "main" is resolved per repository
// with ResolveBranch because it can be "main" or "master".
const (
	Main    = "main"
	Develop = "develop"
)

// MaxBranchLength is the longest allowed full branch name (<type>/<name>).
const MaxBranchLength = 63

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	jiraPattern = regexp.MustCompile(`^([a-z][a-z0-9]*)-([0-9]+)-`)
)

// Def describes one branch type.
type Def struct {
	Kind         string
	Base         string // branch it is created from; "" when CI creates it
	Target       string // branch its PR goes into
	Merge        string // "squash" or "merge" (the API merge_method)
	TitlePrefix  string
	Label        string
	JiraRequired bool
}

var table = []Def{
	{Kind: "feature", Base: Develop, Target: Develop, Merge: "squash", TitlePrefix: "feat", JiraRequired: true},
	{Kind: "bugfix", Base: Develop, Target: Develop, Merge: "squash", TitlePrefix: "fix", JiraRequired: true},
	{Kind: "chore", Base: Develop, Target: Develop, Merge: "squash", TitlePrefix: "chore"},
	{Kind: "release", Base: Develop, Target: Main, Merge: "merge", TitlePrefix: "release", Label: "release-type/<bump>"},
	{Kind: "hotfix", Base: Main, Target: Main, Merge: "squash", TitlePrefix: "fix", Label: "release-type/patch", JiraRequired: true},
	{Kind: "automated", Target: Develop, Merge: "merge"},
	{Kind: "develop", Target: Main, Merge: "merge", Label: "release-type/*"},
}

// Lookup returns the definition of a branch type.
func Lookup(kind string) (Def, bool) {
	for _, d := range table {
		if d.Kind == kind {
			return d, true
		}
	}
	return Def{}, false
}

// ResolveBranch turns a symbolic branch of the table into a real one.
func ResolveBranch(symbolic, main string) string {
	if symbolic == Main {
		return main
	}
	return symbolic
}

// Parsed is a branch name split into its type and name.
type Parsed struct {
	Kind string
	Name string
	Def  Def
}

// Parse validates a full branch name against the model.
func Parse(branch string) (Parsed, error) {
	if branch == Develop {
		d, _ := Lookup(Develop)
		return Parsed{Kind: Develop, Def: d}, nil
	}
	slash := indexByte(branch, '/')
	if slash < 0 {
		return Parsed{}, fmt.Errorf("branch %q: expected <type>/<name>", branch)
	}
	kind, name := branch[:slash], branch[slash+1:]
	d, ok := Lookup(kind)
	if !ok || kind == Develop {
		return Parsed{}, fmt.Errorf("branch %q: unknown branch type %q", branch, kind)
	}
	if !namePattern.MatchString(name) {
		return Parsed{}, fmt.Errorf("branch %q: invalid name %q, it must match %s", branch, name, namePattern)
	}
	if len(branch) > MaxBranchLength {
		return Parsed{}, fmt.Errorf("branch %q: at most %d characters, got %d", branch, MaxBranchLength, len(branch))
	}
	if d.JiraRequired {
		if _, ok := JiraKey(name); !ok {
			return Parsed{}, fmt.Errorf("branch %q: a %s name must start with a Jira key such as proj-31-", branch, kind)
		}
	}
	return Parsed{Kind: kind, Name: name, Def: d}, nil
}

// ValidName reports whether name is a valid branch name part on its own.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// JiraKey extracts the Jira key a branch name starts with, in uppercase.
func JiraKey(name string) (string, bool) {
	m := jiraPattern.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return upper(m[1]) + "-" + m[2], true
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}
