// Package plan decides what gh flow start will create: the branch, where it
// comes from and goes to, the PR title and body, the label and, for a release,
// the next version. It is pure: nothing here touches git or the network, so
// every hostile input is stopped before it can reach either.
package plan

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gh-flow/internal/config"
	"gh-flow/internal/model"
	"gh-flow/internal/version"
)

// MaxTitleLength bounds a title given with --title.
const MaxTitleLength = 200

var (
	jiraFlag    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)
	jiraPrefix  = regexp.MustCompile(`^[a-z][a-z0-9]*-[0-9]+-`)
	startable   = map[string]bool{"feature": true, "bugfix": true, "chore": true, "release": true, "hotfix": true}
	increments  = map[string]bool{"major": true, "minor": true, "patch": true}
	errNoTagYet = "%s has no tag yet, so there is no version to increment; the first version is still an open decision (design §10): create the first tag by hand"
)

// Input is what the user typed plus what the repository says.
type Input struct {
	Kind   string
	Args   []string // <name>, or for a release [<service>] <increment>
	Jira   string   // --jira
	Title  string   // --title
	Config config.Config
	// Tags returns the names of the tags that start with prefix.
	Tags func(prefix string) ([]string, error)
}

// Plan is everything start needs to act.
type Plan struct {
	Def     model.Def
	Branch  string
	Base    string // branch it is created from
	Target  string // branch its PR goes into
	Title   string
	Body    string
	Label   string
	Service string          // release only; the name as written in .gh-flow
	Version version.Version // release only
	// PreviousTag is the latest tag the release increments, for the changelog.
	PreviousTag string // release only
}

// Build validates the input and returns the plan, or an error that says what
// to fix. Nothing is returned for input the model does not accept.
func Build(in Input) (Plan, error) {
	if !startable[in.Kind] {
		return Plan{}, fmt.Errorf("%q cannot be started: use feature, bugfix, chore, release or hotfix", in.Kind)
	}
	def, _ := model.Lookup(in.Kind)
	p := Plan{Def: def, Base: model.ResolveBranch(def.Base, in.Config.Main), Target: model.ResolveBranch(def.Target, in.Config.Main)}

	var err error
	if in.Kind == "release" {
		err = p.release(in)
	} else {
		err = p.work(in)
	}
	if err != nil {
		return Plan{}, err
	}
	if in.Title != "" {
		if p.Title, err = cleanTitle(in.Title); err != nil {
			return Plan{}, err
		}
	}
	return p, nil
}

// work plans feature, bugfix, chore and hotfix.
func (p *Plan) work(in Input) error {
	if len(in.Args) != 1 {
		return fmt.Errorf("usage: gh flow start %s <name> [--jira <KEY>]", in.Kind)
	}
	name := in.Args[0]
	if !model.ValidName(name) { // before the Jira prefix can hide a leading "-"
		return fmt.Errorf("invalid name %q: lowercase letters, digits, dots and dashes, starting with a letter or digit", name)
	}
	if in.Jira != "" {
		if !jiraFlag.MatchString(in.Jira) {
			return fmt.Errorf("--jira %q is not a Jira key such as PROJ-31", in.Jira)
		}
		name = strings.ToLower(in.Jira) + "-" + name
	}
	branch := in.Kind + "/" + name
	parsed, err := model.Parse(branch)
	if err != nil {
		return err
	}
	p.Branch = branch
	if in.Kind == "hotfix" {
		p.Label = "release-type/patch"
	}

	words := strings.ReplaceAll(jiraPrefix.ReplaceAllString(parsed.Name, ""), "-", " ")
	if strings.TrimSpace(words) == "" {
		return fmt.Errorf("branch %q: after the Jira key there must be a short description", branch)
	}
	body := "Created with gh flow start."
	if key, ok := model.JiraKey(parsed.Name); ok {
		p.Title = fmt.Sprintf("%s(%s): %s", p.Def.TitlePrefix, key, words)
		body = "Jira: " + key + "\n\n" + body
	} else {
		p.Title = fmt.Sprintf("%s: %s", p.Def.TitlePrefix, words)
	}
	p.Body = body
	return nil
}

// release plans release/<service>-<version> from the latest tag.
func (p *Plan) release(in Input) error {
	var service, incr string
	switch {
	case len(in.Config.Services) > 0 && len(in.Args) == 2:
		for _, s := range in.Config.Services {
			if strings.EqualFold(s, in.Args[0]) {
				service = s
			}
		}
		if service == "" {
			return fmt.Errorf("%q is not a service listed in .gh-flow (%s)", in.Args[0], strings.Join(in.Config.Services, ", "))
		}
		incr = in.Args[1]
	case len(in.Config.Services) == 0 && len(in.Args) == 1:
		incr = in.Args[0]
	case len(in.Config.Services) > 0:
		return fmt.Errorf("usage: gh flow start release <service> <major|minor|patch> (services: %s)", strings.Join(in.Config.Services, ", "))
	default:
		return errors.New("usage: gh flow start release <major|minor|patch> (.gh-flow lists no services)")
	}
	if !increments[incr] {
		return fmt.Errorf("the increment must be major, minor or patch, not %q", incr)
	}

	prefix, label := "", service
	if service != "" {
		prefix = service + "/"
	} else {
		label = "the repository"
	}
	tags, err := in.Tags(prefix)
	if err != nil {
		return fmt.Errorf("reading the tags of %s: %w", label, err)
	}
	current, found := version.Latest(prefix, tags)
	if !found {
		return fmt.Errorf(errNoTagYet, label)
	}
	next, err := current.Bump(incr)
	if err != nil {
		return err
	}

	name := next.String()
	title := "release: " + name
	if service != "" {
		name = strings.ToLower(service) + "-" + name
		title = fmt.Sprintf("release: %s %s", service, next)
	}
	branch := "release/" + name
	if _, err := model.Parse(branch); err != nil {
		return err
	}
	p.Branch, p.Title, p.Service, p.Version = branch, title, service, next
	p.PreviousTag = prefix + current.String()
	p.Label = "release-type/" + incr
	p.Body = fmt.Sprintf("Release %s: %s -> %s (%s).\n\nCreated with gh flow start.", label, current, next, incr)
	return nil
}

// cleanTitle accepts a title the user typed: it ends up in the PR, so it is
// bounded and free of control characters (terminal escape sequences).
func cleanTitle(t string) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" {
		return "", errors.New("--title is empty")
	}
	if utf8.RuneCountInString(t) > MaxTitleLength {
		return "", fmt.Errorf("--title is longer than %d characters", MaxTitleLength)
	}
	for _, r := range t {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return "", errors.New("--title has control characters")
		}
	}
	return t, nil
}
