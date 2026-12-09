// Package release decides what gh mate tag must create for a merged release or
// hotfix PR: the tag, its version and the sync branch. It is pure; everything
// it needs comes in through Input, and anything it cannot prove is an error.
package release

import (
	"errors"
	"fmt"
	"strings"

	"gh-mate/internal/check"
	"gh-mate/internal/config"
	"gh-mate/internal/model"
	"gh-mate/internal/version"
)

// Tag is an existing tag and the commit it points at ("" when unknown).
type Tag struct{ Name, SHA string }

// PR is the part of a merged pull request the decision needs.
type PR struct {
	Head, Base string
	Merged     bool
	MergeSHA   string // the merge commit on the base branch, a full hash
	Labels     []string
}

// Input is everything Decide needs.
type Input struct {
	PR     PR
	Config config.Config // read from the PR's base branch
	// Tags lists the tags that start with prefix.
	Tags func(prefix string) ([]Tag, error)
}

// Result says what to create.
type Result struct {
	Kind          string // "release" or "hotfix"
	Service       string // as written in .gh-mate; "" without services
	Version       version.Version
	Tag           string
	Commit        string // the merge commit the tag goes on
	SyncBranch    string // automated/sync-<service>-<version>; "" on a support line
	Base          string // the branch the PR was merged into: main, or a support line
	Support       bool   // the hotfix went into a support line: nothing to sync back
	Line          version.Line
	AlreadyTagged bool // the tag is already on Commit: only the later steps remain
}

// Decide validates the PR and works out the tag. Nothing is created here.
func Decide(in Input) (Result, error) {
	pr := in.PR
	if !pr.Merged {
		return Result{}, errors.New("the pull request is not merged: gh mate tag only tags what is already on the main branch")
	}
	if pr.MergeSHA == "" {
		return Result{}, errors.New("the pull request has no merge commit hash, so there is nothing safe to tag")
	}
	parsed, err := model.Parse(pr.Head)
	if err != nil {
		return Result{}, err
	}
	var line version.Line
	onLine := false
	if pr.Base != in.Config.Main {
		// Only a hotfix goes into a support line.
		if name, ok := strings.CutPrefix(pr.Base, "support/"); ok && parsed.Kind == "hotfix" {
			_, line, onLine = check.SplitSupport(name, in.Config.Services)
		}
		if !onLine {
			return Result{}, fmt.Errorf("the pull request was merged into %q, not into the main branch %q", pr.Base, in.Config.Main)
		}
	}
	if parsed.Kind != "release" && parsed.Kind != "hotfix" {
		return Result{}, fmt.Errorf("a %s branch is not tagged: only release/* and hotfix/* are", parsed.Kind)
	}

	r := Result{Kind: parsed.Kind, Commit: pr.MergeSHA, Base: pr.Base, Support: onLine, Line: line}
	if parsed.Kind == "release" {
		err = r.release(in, parsed)
	} else {
		err = r.hotfix(in)
	}
	if err != nil {
		return Result{}, err
	}

	if r.Support {
		// The fix stays on its line: taking it to develop and main is the user's.
		return r, nil
	}
	sync := "automated/sync-" + r.Version.String()
	if r.Service != "" {
		sync = "automated/sync-" + strings.ToLower(r.Service) + "-" + r.Version.String()
	}
	if _, err := model.Parse(sync); err != nil {
		return Result{}, err
	}
	r.SyncBranch = sync
	return r, nil
}

func names(tags []Tag) []string {
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = t.Name
	}
	return out
}

func prefixOf(service string) string {
	if service == "" {
		return ""
	}
	return service + "/"
}

func violationsError(vs []check.Violation) error {
	var lines []string
	for _, v := range vs {
		lines = append(lines, fmt.Sprintf("[%s] %s", v.Rule, v.Message))
	}
	return errors.New("the pull request does not follow the Gitflow model: " + strings.Join(lines, "; "))
}

func (r *Result) validate(in Input, tags []Tag) error {
	cfg := in.Config
	cfg.Convention = "" // checked before the merge; a merged PR is not held back by it
	vs, err := check.Validate(check.Input{Head: in.PR.Head, Base: in.PR.Base, Labels: in.PR.Labels, Config: cfg,
		Tags: func(string) ([]string, error) { return names(tags), nil }})
	if err != nil {
		return err
	}
	if len(vs) > 0 {
		return violationsError(vs)
	}
	return nil
}

// release takes the version from the branch name, as the PR announced it.
func (r *Result) release(in Input, p model.Parsed) error {
	service, v, ok := check.SplitRelease(p.Name, in.Config.Services)
	if !ok {
		return r.validate(in, nil) // reports the release-name rule
	}
	tags, err := in.Tags(prefixOf(service))
	if err != nil {
		return fmt.Errorf("reading the tags: %w", err)
	}
	r.Service, r.Version, r.Tag = service, v, prefixOf(service)+v.String()
	for _, t := range tags {
		if t.Name != r.Tag {
			continue
		}
		if t.SHA != r.Commit {
			return fmt.Errorf("the tag %s already exists on another commit; gh mate never moves a tag", r.Tag)
		}
		r.AlreadyTagged = true
		return nil
	}
	return r.validate(in, tags) // includes: the version is still the next one
}

// hotfix increments the patch of the latest tag of its service: the only one,
// or with several the one its service/* label names.
func (r *Result) hotfix(in Input) error {
	switch len(in.Config.Services) {
	case 0:
	case 1:
		r.Service = in.Config.Services[0]
	default:
		var ok bool
		if r.Service, ok = check.HotfixService(in.PR.Labels, in.Config.Services); !ok {
			return r.validate(in, nil) // reports the service-label rule
		}
	}
	prefix := prefixOf(r.Service)
	tags, err := in.Tags(prefix)
	if err != nil {
		return fmt.Errorf("reading the tags: %w", err)
	}
	if err := r.validate(in, tags); err != nil {
		return err
	}
	for _, t := range tags { // a rerun finds its own tag instead of incrementing again
		if t.SHA == r.Commit {
			if v, err := version.Parse(strings.TrimPrefix(t.Name, prefix)); err == nil {
				r.Version, r.Tag, r.AlreadyTagged = v, t.Name, true
				return nil
			}
		}
	}
	if r.Support {
		current, found := version.LatestIn(prefix, r.Line, names(tags))
		if !found {
			return fmt.Errorf("there is no tag of the line %s (%s%s.*) to increment for this hotfix", r.Line, prefix, r.Line)
		}
		next, err := current.Bump("patch")
		if err != nil {
			return err
		}
		r.Version, r.Tag = next, prefix+next.String()
		return nil
	}
	current, found := version.Latest(prefix, names(tags))
	if !found {
		return errors.New("there is no previous tag to increment for this hotfix; the first version is still an open decision (design §10)")
	}
	next, err := current.Bump("patch")
	if err != nil {
		return err
	}
	r.Version, r.Tag = next, prefix+next.String()
	return nil
}
