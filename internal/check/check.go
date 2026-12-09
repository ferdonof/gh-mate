// Package check validates a pull request against the fixed Gitflow model.
// It is pure: everything it needs comes in through Input, so the same rules
// run in the developer's terminal and in CI.
package check

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gh-mate/internal/commitmsg"
	"gh-mate/internal/config"
	"gh-mate/internal/model"
	"gh-mate/internal/version"
)

// Input is everything the rules need to know about a PR.
type Input struct {
	Head   string // head branch of the PR
	Base   string // base (target) branch of the PR
	Labels []string
	Title  string
	// Commits returns the subjects of the PR's commits.
	Commits func() ([]string, error)
	Config  config.Config // read from the PR's TARGET branch, never from its head
	// Tags returns the names of the tags that start with prefix.
	Tags func(prefix string) ([]string, error)
	// Listed returns the versions of the service whose CHANGELOG.md section, on
	// the head of the PR, lists it. Nil for a PR that is already merged.
	Listed func(service string) ([]string, error)
}

// Violation is one broken rule.
type Violation struct{ Rule, Message string }

const labelPrefix = "release-type/"

var (
	releaseName = regexp.MustCompile(`^(.+)-([0-9]+\.[0-9]+\.[0-9]+)$`)
	increments  = map[string]bool{"major": true, "minor": true, "patch": true}
)

// SupportTarget says whether base is a support line, support/<line> or
// support/<service>-<line>, and for which service ("" without services). A hotfix
// is the only PR that may go into one.
func SupportTarget(base string, services []string) (service string, ok bool) {
	name, found := strings.CutPrefix(base, "support/")
	if !found {
		return "", false
	}
	service, _, ok = SplitSupport(name, services)
	return service, ok
}

// Validate returns every broken rule. An error means the PR could not be
// validated (for example the tags could not be read); it is never a pass.
func Validate(in Input) ([]Violation, error) {
	p, err := model.Parse(in.Head)
	if err != nil {
		return []Violation{{"branch-name", err.Error()}}, nil
	}
	if p.Kind == model.Develop {
		return []Violation{{"target", model.Develop + " is never the head of a pull request: it reaches " + in.Config.Main + " through a release, started with gh mate start release"}}, nil
	}
	if p.Kind == "support" {
		return []Violation{{"target", fmt.Sprintf("%s is a maintenance branch: it is never the head of a pull request; a fix for it is a hotfix started with gh mate start hotfix --on %s", in.Head, in.Head)}}, nil
	}
	var vs []Violation

	want := model.ResolveBranch(p.Def.Target, in.Config.Main)
	if p.Kind == "hotfix" {
		if service, ok := SupportTarget(in.Base, in.Config.Services); ok {
			want = in.Base
			// With several services the label says which one the fix is for, and the
			// line must be the line of that same service.
			if labelled, found := HotfixService(in.Labels, in.Config.Services); len(in.Config.Services) > 1 && found && !strings.EqualFold(labelled, service) {
				vs = append(vs, Violation{"target", fmt.Sprintf("this hotfix is for the service %q, but %q is a support line of %q", labelled, in.Base, service)})
			}
		}
	}
	if in.Base != want {
		vs = append(vs, Violation{"target", fmt.Sprintf("a %s PR must target %s, not %q", describe(p), want, in.Base)})
	}

	bump, labelOK, lv := checkLabels(p, in.Labels)
	vs = append(vs, lv...)

	if p.Kind == "hotfix" && len(in.Config.Services) > 1 {
		if _, ok := HotfixService(in.Labels, in.Config.Services); !ok {
			vs = append(vs, serviceViolation(in.Labels, in.Config.Services))
		}
	}

	if p.Kind == "hotfix" && in.Listed != nil {
		sv, err := checkSection(in)
		if err != nil {
			return nil, err
		}
		vs = append(vs, sv...)
	}

	// Only a squashed branch: its title becomes the commit on the target. A
	// release and a sync are merged and keep their history.
	if in.Config.Convention != "" && p.Def.Merge == "squash" {
		cv, err := checkConvention(p, in)
		if err != nil {
			return nil, err
		}
		vs = append(vs, cv...)
	}

	if p.Kind == "release" {
		rv, err := checkRelease(p, in, bump, labelOK)
		if err != nil {
			return nil, err
		}
		vs = append(vs, rv...)
	}
	return vs, nil
}

// checkSection refuses a hotfix whose changelog section carries a version that
// was tagged without it: another release or hotfix of the service came first.
func checkSection(in Input) ([]Violation, error) {
	service := ""
	switch {
	case len(in.Config.Services) == 1:
		service = in.Config.Services[0]
	case len(in.Config.Services) > 1:
		var ok bool
		if service, ok = HotfixService(in.Labels, in.Config.Services); !ok {
			return nil, nil // the service label rule already failed
		}
	}
	versions, err := in.Listed(service)
	if err != nil || len(versions) == 0 {
		return nil, err
	}
	prefix := ""
	if service != "" {
		prefix = service + "/"
	}
	tags, err := in.Tags(prefix)
	if err != nil {
		return nil, fmt.Errorf("reading the tags: %w", err)
	}
	var vs []Violation
	for _, v := range versions {
		if slices.Contains(tags, prefix+v) {
			vs = append(vs, Violation{"changelog", fmt.Sprintf("CHANGELOG.md lists this hotfix under %q, which is already tagged without it; run the same gh mate start hotfix command again", prefix+v)})
		}
	}
	return vs, nil
}

// checkConvention holds the title to the prefix of the branch type, and every
// commit to any Conventional Commits type. Both strings come from the API, so
// they are only printed quoted.
func checkConvention(p model.Parsed, in Input) ([]Violation, error) {
	var vs []Violation
	if kind, ok := commitmsg.Type(in.Title); !ok || kind != p.Def.TitlePrefix {
		vs = append(vs, Violation{"title", fmt.Sprintf("the title of a %s PR must start with %q, not %q", describe(p), p.Def.TitlePrefix+": ", in.Title)})
	}
	if in.Commits == nil {
		return nil, errors.New("the commits of the pull request cannot be read")
	}
	subjects, err := in.Commits()
	if err != nil {
		return nil, fmt.Errorf("reading the commits: %w", err)
	}
	for _, s := range subjects {
		if !commitmsg.Valid(s) {
			vs = append(vs, Violation{"commits", fmt.Sprintf("commit %q is not type(scope)!: description", s)})
		}
	}
	return vs, nil
}

func describe(p model.Parsed) string { return p.Kind + "/* branch" }

// checkLabels returns the increment the release-type label announces.
func checkLabels(p model.Parsed, labels []string) (bump string, ok bool, vs []Violation) {
	var found []string
	for _, l := range labels {
		if strings.HasPrefix(l, labelPrefix) {
			found = append(found, strings.TrimPrefix(l, labelPrefix))
		}
	}
	switch p.Kind {
	case "release":
		if len(found) != 1 || !increments[found[0]] {
			return "", false, []Violation{{"label", fmt.Sprintf("a %s PR needs exactly one of release-type/major, release-type/minor or release-type/patch, found %s", describe(p), listOrNone(found))}}
		}
		return found[0], true, nil
	case "hotfix":
		if len(found) != 1 || found[0] != "patch" {
			return "", false, []Violation{{"label", fmt.Sprintf("a hotfix/* PR needs exactly the label release-type/patch, found %s", listOrNone(found))}}
		}
		return "patch", true, nil
	}
	return "", false, nil
}

// ServiceLabels returns the labels that name a service. GitHub compares label
// names ignoring case.
func ServiceLabels(labels []string) []string {
	n := len(model.ServiceLabelPrefix)
	var out []string
	for _, l := range labels {
		if len(l) >= n && strings.EqualFold(l[:n], model.ServiceLabelPrefix) {
			out = append(out, l)
		}
	}
	return out
}

// HotfixService is the service the labels of a hotfix name, as written in
// .gh-mate. Only exactly one label naming a listed service counts.
func HotfixService(labels, services []string) (string, bool) {
	found := ServiceLabels(labels)
	if len(found) != 1 {
		return "", false
	}
	for _, s := range services {
		if strings.EqualFold(s, found[0][len(model.ServiceLabelPrefix):]) {
			return s, true
		}
	}
	return "", false
}

func serviceViolation(labels, services []string) Violation {
	var found []string
	for _, l := range ServiceLabels(labels) {
		found = append(found, fmt.Sprintf("%q", l)) // labels come from the API: never print them raw
	}
	got := "none"
	if len(found) > 0 {
		got = strings.Join(found, ", ")
	}
	want := make([]string, len(services))
	for i, s := range services {
		want[i] = model.ServiceLabelPrefix + s
	}
	return Violation{"service-label", fmt.Sprintf("a hotfix/* PR of this repository needs exactly one of %s, found %s", strings.Join(want, ", "), got)}
}

func listOrNone(found []string) string {
	if len(found) == 0 {
		return "none"
	}
	quoted := make([]string, len(found))
	for i, f := range found {
		quoted[i] = fmt.Sprintf("%q", labelPrefix+f) // labels come from the API: never print them raw
	}
	return strings.Join(quoted, ", ")
}

// checkRelease validates release/<service>-<version> and that the version is
// still the next one after the latest tag.
func checkRelease(p model.Parsed, in Input, bump string, labelOK bool) ([]Violation, error) {
	service, announced, ok := SplitRelease(p.Name, in.Config.Services)
	if !ok {
		shape := "release/<service>-<MAJOR.MINOR.PATCH> with a service listed in .gh-mate"
		if len(in.Config.Services) == 0 {
			shape = "release/<MAJOR.MINOR.PATCH>"
		}
		return []Violation{{"release-name", fmt.Sprintf("release branch %q must look like %s", in.Head, shape)}}, nil
	}
	if !labelOK {
		return nil, nil // the label rule already failed; there is no increment to compare with
	}
	prefix := ""
	if service != "" {
		prefix = service + "/"
	}
	tags, err := in.Tags(prefix)
	if err != nil {
		return nil, fmt.Errorf("reading the tags of %q: %w", strings.TrimSuffix(prefix, "/"), err)
	}
	current, found := version.Latest(prefix, tags)
	if !found {
		return nil, nil // the first version of a service is an open decision; nothing to compare
	}
	next, err := current.Bump(bump)
	if err != nil {
		return nil, err
	}
	if announced != next {
		name := service
		if name == "" {
			name = "the repository"
		}
		return []Violation{{"stale-version", fmt.Sprintf("%s announces %s, but the next version of %s after %s with %s%s is %s; recreate the branch with gh mate start",
			in.Head, announced, name, current, labelPrefix, bump, next)}}, nil
	}
	return nil, nil
}

// SplitSupport reads the name of a support branch, the part after "support/":
// <line> without services, <service>-<line> with them (the service as written in
// .gh-mate, matched without regard to case). The line is MAJOR.MINOR.
func SplitSupport(name string, services []string) (service string, line version.Line, ok bool) {
	if len(services) == 0 {
		line, err := version.ParseLine(name)
		return "", line, err == nil
	}
	i := strings.LastIndex(name, "-")
	if i <= 0 {
		return "", version.Line{}, false
	}
	line, err := version.ParseLine(name[i+1:])
	if err != nil {
		return "", version.Line{}, false
	}
	for _, s := range services {
		if strings.EqualFold(s, name[:i]) {
			return s, line, true
		}
	}
	return "", version.Line{}, false
}

// SplitRelease reads the name of a release branch. With services configured it
// is <service>-<version> (the service in lowercase, as the model requires); the
// returned service keeps the name written in .gh-mate. Without services it is
// just <version>.
func SplitRelease(name string, services []string) (service string, v version.Version, ok bool) {
	if len(services) == 0 {
		v, err := version.Parse(name)
		return "", v, err == nil
	}
	m := releaseName.FindStringSubmatch(name)
	if m == nil {
		return "", version.Version{}, false
	}
	v, err := version.Parse(m[2])
	if err != nil {
		return "", version.Version{}, false
	}
	for _, s := range services {
		if strings.EqualFold(s, m[1]) {
			return s, v, true
		}
	}
	return "", version.Version{}, false
}
