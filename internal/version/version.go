// Package version handles the semantic versions gh mate publishes as tags.
// Only plain MAJOR.MINOR.PATCH is accepted: no prefix, no pre-release, no build metadata.
package version

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Version is MAJOR.MINOR.PATCH.
type Version struct{ Major, Minor, Patch int }

var pattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Parse reads a strict MAJOR.MINOR.PATCH.
func Parse(s string) (Version, error) {
	m := pattern.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a MAJOR.MINOR.PATCH version", s)
	}
	var n [3]int
	for i := range n {
		v, err := strconv.Atoi(m[i+1])
		if err != nil {
			return Version{}, fmt.Errorf("%q: number out of range", s)
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2]}, nil
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Bump applies "major", "minor" or "patch".
func (v Version) Bump(kind string) (Version, error) {
	switch kind {
	case "major":
		return Version{v.Major + 1, 0, 0}, nil
	case "minor":
		return Version{v.Major, v.Minor + 1, 0}, nil
	case "patch":
		return Version{v.Major, v.Minor, v.Patch + 1}, nil
	}
	return Version{}, fmt.Errorf("unknown increment %q: expected major, minor or patch", kind)
}

// Less orders versions numerically.
func (v Version) Less(o Version) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	return v.Patch < o.Patch
}

// Latest returns the highest version among tags named prefix+MAJOR.MINOR.PATCH
// (prefix is "<service>/" in a monorepo and "" otherwise). Other tags are ignored.
func Latest(prefix string, tags []string) (Version, bool) {
	var best Version
	found := false
	for _, tag := range tags {
		if !strings.HasPrefix(tag, prefix) {
			continue
		}
		v, err := Parse(tag[len(prefix):])
		if err != nil {
			continue
		}
		if !found || best.Less(v) {
			best, found = v, true
		}
	}
	return best, found
}

// Line is the MAJOR.MINOR of a maintenance line: every version 1.2.x belongs to
// the line 1.2.
type Line struct{ Major, Minor int }

var linePattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// ParseLine reads a strict MAJOR.MINOR.
func ParseLine(s string) (Line, error) {
	m := linePattern.FindStringSubmatch(s)
	if m == nil {
		return Line{}, fmt.Errorf("%q is not a MAJOR.MINOR line", s)
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return Line{}, fmt.Errorf("%q: number out of range", s)
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return Line{}, fmt.Errorf("%q: number out of range", s)
	}
	return Line{major, minor}, nil
}

func (l Line) String() string { return fmt.Sprintf("%d.%d", l.Major, l.Minor) }

// In says whether the version belongs to the line.
func (v Version) In(l Line) bool { return v.Major == l.Major && v.Minor == l.Minor }

// LatestIn is Latest restricted to the versions of one line.
func LatestIn(prefix string, l Line, tags []string) (Version, bool) {
	var best Version
	found := false
	for _, tag := range tags {
		if !strings.HasPrefix(tag, prefix) {
			continue
		}
		v, err := Parse(tag[len(prefix):])
		if err != nil || !v.In(l) {
			continue
		}
		if !found || best.Less(v) {
			best, found = v, true
		}
	}
	return best, found
}
