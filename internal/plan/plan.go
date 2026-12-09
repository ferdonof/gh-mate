// Package plan decides what gh mate start will create: the branch, where it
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

	"golang.org/x/text/unicode/norm"

	"gh-mate/internal/check"
	"gh-mate/internal/commitmsg"
	"gh-mate/internal/config"
	"gh-mate/internal/model"
	"gh-mate/internal/version"
)

// MaxTitleLength bounds a title, typed as the name or given with --title.
const MaxTitleLength = 200

var (
	kebabWord   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+$`)
	notInBranch = regexp.MustCompile(`[^a-z0-9.]+`)
	dots        = regexp.MustCompile(`\.{2,}`)
	startable   = map[string]bool{"feature": true, "bugfix": true, "chore": true, "release": true, "hotfix": true, "support": true}
	increments  = map[string]bool{"major": true, "minor": true, "patch": true}
	errNoTagYet = "%s has no tag yet, so there is no version to increment; the first version is still an open decision (design §10): create the first tag by hand"
)

// Input is what the user typed plus what the repository says.
type Input struct {
	Kind  string
	Args  []string // the name in words, or for a release [<service>] <increment>
	Title string   // --title
	// On is the support branch a hotfix is for (--on support/1.2): it is cut from
	// there and its PR goes there.
	On     string
	Config config.Config
	// Tags returns the names of the tags that start with prefix.
	Tags func(prefix string) ([]string, error)
	// Auto decides the increment of a release when the user typed auto. It gets the
	// service ("" without services), the latest tag of it and the base the release
	// is cut from. Without it, auto is an error: the increment is never guessed.
	Auto func(service, previousTag, base string) (Decision, error)
}

// Decision is what Auto answers: the increment (major, minor or patch) and the
// sentence that says why, which start shows before it creates anything.
type Decision struct {
	Increment string
	Reason    string
}

// Plan is everything start needs to act.
type Plan struct {
	Def    model.Def
	Branch string
	Base   string // branch it is created from
	Target string // branch its PR goes into
	Title  string
	Body   string
	Label  string
	// AutoReason says why the increment of a release is what it is, when it was
	// decided and not typed.
	AutoReason string
	// ServiceLabel says which service a hotfix of a monorepo belongs to.
	ServiceLabel string
	Service      string          // release and hotfix; the name as written in .gh-mate
	Version      version.Version // release; a hotfix gets it from NextPatch
	// Line is the support line a hotfix is for, when it has one (--on).
	Line   version.Line
	OnLine bool
	// PreviousTag is the latest tag the version increments; empty when there is none.
	PreviousTag string
}

// Labels are the labels of the PR.
func (p Plan) Labels() []string {
	var out []string
	for _, l := range []string{p.Label, p.ServiceLabel} {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Split reads "feature/crear sistema login", which names the type and the first
// words at once.
func Split(kind string, args []string) (string, []string) {
	if k, first, ok := strings.Cut(kind, "/"); ok && k != "release" {
		return k, append([]string{first}, args...)
	}
	return kind, args
}

// Build validates the input and returns the plan, or an error that says what
// to fix. Nothing is returned for input the model does not accept.
func Build(in Input) (Plan, error) {
	in.Kind, in.Args = Split(in.Kind, in.Args)
	if !startable[in.Kind] {
		return Plan{}, fmt.Errorf("%q cannot be started: use feature, bugfix, chore, release, hotfix or support", in.Kind)
	}
	if in.On != "" && in.Kind != "hotfix" {
		return Plan{}, errors.New("--on only goes with a hotfix: it names the support line the fix is for")
	}
	def, _ := model.Lookup(in.Kind)
	p := Plan{Def: def, Base: model.ResolveBranch(def.Base, in.Config.Main), Target: model.ResolveBranch(def.Target, in.Config.Main)}

	var err error
	switch in.Kind {
	case "release":
		err = p.release(in)
	case "support":
		err = p.support(in)
	default:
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
	if in.Config.Convention != "" && def.Merge == "squash" {
		if err := p.conventional(); err != nil {
			return Plan{}, err
		}
	}
	return p, nil
}

// conventional puts the prefix of the branch type on the title, which is what
// the squash leaves on the target. What the user typed may already have it.
func (p *Plan) conventional() error {
	if kind, ok := commitmsg.Type(p.Title); ok {
		if kind != p.Def.TitlePrefix {
			return fmt.Errorf("the title of a %s branch starts with %q, not %q", p.Def.Kind, p.Def.TitlePrefix+":", kind+":")
		}
		return nil
	}
	p.Title = p.Def.TitlePrefix + ": " + p.Title
	return nil
}

// work plans feature, bugfix, chore and hotfix: the words the user typed are the
// PR title, and their kebab-case form is the branch.
func (p *Plan) work(in Input) error {
	usage := fmt.Errorf("usage: gh mate start %s <name in words>, such as: gh mate start %s create login", in.Kind, in.Kind)
	args := in.Args
	if in.Kind == "hotfix" {
		var err error
		if args, err = p.hotfixService(in); err != nil {
			return err
		}
	}
	if in.On != "" {
		if err := p.onSupport(in); err != nil {
			return err
		}
	}
	words := strings.Join(strings.Fields(strings.Join(args, " ")), " ")
	if words == "" {
		return usage
	}
	title, err := cleanTitle(words)
	if err != nil {
		return fmt.Errorf("the name: %w", err)
	}
	name := slug(title, model.MaxBranchLength-len(in.Kind)-1)
	if name == "" {
		return fmt.Errorf("%q has no letter or digit to name a branch with; %w", words, usage)
	}
	branch := in.Kind + "/" + name
	if _, err := model.Parse(branch); err != nil {
		return err
	}
	if kebabWord.MatchString(title) {
		title = strings.ReplaceAll(title, "-", " ")
	}
	// A convention keeps the words as typed; a plain title gets a capital.
	if in.Config.Convention == "" {
		first, size := utf8.DecodeRuneInString(title)
		title = string(unicode.ToUpper(first)) + title[size:]
	}
	p.Branch, p.Title = branch, title
	p.Body = "Created with gh mate start."
	if in.Kind == "hotfix" {
		p.Label = "release-type/patch"
	}
	return nil
}

// onSupport points a hotfix at a support line: it is cut from that branch and its
// PR goes into it. The line must belong to the service of the hotfix.
func (p *Plan) onSupport(in Input) error {
	name, ok := strings.CutPrefix(in.On, "support/")
	if !ok || name == "" {
		return fmt.Errorf("--on takes a support branch, such as support/1.2; %q is not one", in.On)
	}
	service, line, ok := check.SplitSupport(name, in.Config.Services)
	if !ok {
		return fmt.Errorf("%q is not a support line of this repository: it is support/<line>, or support/<service>-<line> when .gh-mate lists services, and the line is MAJOR.MINOR", in.On)
	}
	if service != p.Service {
		return fmt.Errorf("the support line %s is for the service %q, but this hotfix is for %q", in.On, service, p.Service)
	}
	p.Base, p.Target, p.Line, p.OnLine = in.On, in.On, line, true
	return nil
}

// slug turns words into the name part of a branch: accents are dropped, anything
// else that is not a letter, a digit or a dot becomes one dash, and a long name
// is cut at a word. It holds nothing git would read as an option or refuse.
func slug(words string, max int) string {
	var plain strings.Builder
	for _, r := range norm.NFD.String(words) {
		if !unicode.Is(unicode.Mn, r) {
			plain.WriteRune(unicode.ToLower(r))
		}
	}
	s := notInBranch.ReplaceAllString(plain.String(), "-")
	s = strings.Trim(dots.ReplaceAllString(s, "."), "-.")
	if len(s) > max {
		cut := s[:max]
		if i := strings.LastIndex(cut, "-"); i > 0 && s[max] != '-' {
			cut = cut[:i]
		}
		s = strings.Trim(cut, "-.")
	}
	if rest, ok := strings.CutSuffix(s, ".lock"); ok {
		s = rest + "-lock"
	}
	return s
}

// support plans support/<service>-<line>, a maintenance branch cut from the latest
// tag of the line: PreviousTag is that tag, and the base. It has no PR, so it has
// no title either.
func (p *Plan) support(in Input) error {
	if in.Title != "" {
		return errors.New("a support branch has no PR, so --title does not apply to it")
	}
	var service, raw string
	switch {
	case len(in.Config.Services) > 0 && len(in.Args) == 2:
		var ok bool
		if service, ok = findService(in.Config.Services, in.Args[0]); !ok {
			return fmt.Errorf("%q is not a service listed in .gh-mate (%s)", in.Args[0], strings.Join(in.Config.Services, ", "))
		}
		raw = in.Args[1]
	case len(in.Config.Services) == 0 && len(in.Args) == 1:
		raw = in.Args[0]
	case len(in.Config.Services) > 0:
		return fmt.Errorf("usage: gh mate start support <service> <line> (the line is MAJOR.MINOR, like 1.2; services: %s)", strings.Join(in.Config.Services, ", "))
	default:
		return errors.New("usage: gh mate start support <line> (the line is MAJOR.MINOR, like 1.2; .gh-mate lists no services)")
	}
	line, err := version.ParseLine(raw)
	if err != nil {
		return fmt.Errorf("%w: the line of a support branch is MAJOR.MINOR, like 1.2", err)
	}

	prefix, name, label := "", line.String(), "the repository"
	if service != "" {
		prefix, name, label = service+"/", strings.ToLower(service)+"-"+line.String(), service
	}
	tags, err := in.Tags(prefix)
	if err != nil {
		return fmt.Errorf("reading the tags of %s: %w", label, err)
	}
	latest, found := version.LatestIn(prefix, line, tags)
	if !found {
		return fmt.Errorf("there is no tag of the line %s for %s (%s%s.*): a support branch is cut from the latest tag of its line", line, label, prefix, line)
	}
	p.Branch, p.Service, p.PreviousTag = "support/"+name, service, prefix+latest.String()
	if _, err := model.Parse(p.Branch); err != nil {
		return err
	}
	return nil
}

// release plans release/<service>-<version> from the latest tag.
func (p *Plan) release(in Input) error {
	var service, incr string
	switch {
	case len(in.Config.Services) > 0 && len(in.Args) == 2:
		var ok bool
		if service, ok = findService(in.Config.Services, in.Args[0]); !ok {
			return fmt.Errorf("%q is not a service listed in .gh-mate (%s)", in.Args[0], strings.Join(in.Config.Services, ", "))
		}
		incr = in.Args[1]
	case len(in.Config.Services) == 0 && len(in.Args) == 1:
		incr = in.Args[0]
	case len(in.Config.Services) > 0:
		return fmt.Errorf("usage: gh mate start release <service> <major|minor|patch|auto> (services: %s)", strings.Join(in.Config.Services, ", "))
	default:
		return errors.New("usage: gh mate start release <major|minor|patch|auto> (.gh-mate lists no services)")
	}
	auto := incr == "auto"
	if !auto && !increments[incr] {
		return fmt.Errorf("the increment must be major, minor, patch or auto, not %q", incr)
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
	if auto {
		if in.Auto == nil {
			return errors.New("auto needs the pull requests since the last tag, which cannot be read here; type major, minor or patch")
		}
		d, err := in.Auto(service, prefix+current.String(), p.Base)
		if err != nil {
			return err
		}
		if !increments[d.Increment] {
			return fmt.Errorf("the increment decided for the release must be major, minor or patch, not %q", d.Increment)
		}
		incr, p.AutoReason = d.Increment, d.Reason
	}
	next, err := current.Bump(incr)
	if err != nil {
		return err
	}

	name := next.String()
	title := "RELEASE v" + name
	if service != "" {
		name = strings.ToLower(service) + "-" + name
		title = fmt.Sprintf("RELEASE %s v%s", service, next)
	}
	branch := "release/" + name
	if _, err := model.Parse(branch); err != nil {
		return err
	}
	p.Branch, p.Title, p.Service, p.Version = branch, title, service, next
	p.PreviousTag = prefix + current.String()
	p.Label = "release-type/" + incr
	p.Body = fmt.Sprintf("Release %s: %s -> %s (%s).\n\nCreated with gh mate start.", label, current, next, incr)
	return nil
}

// CheckTitle says whether Build would accept t as a title.
func CheckTitle(t string) error {
	_, err := cleanTitle(t)
	return err
}

// cleanTitle accepts a title the user typed: it ends up in the PR, so it is
// bounded and free of control characters (terminal escape sequences).
func cleanTitle(t string) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" {
		return "", errors.New("the title is empty")
	}
	if utf8.RuneCountInString(t) > MaxTitleLength {
		return "", fmt.Errorf("the title is longer than %d characters", MaxTitleLength)
	}
	for _, r := range t {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return "", errors.New("the title has control characters")
		}
	}
	return t, nil
}

// maxLabel is the longest label GitHub takes.
const maxLabel = 50

// hotfixService reads the service of a hotfix and returns the words of its
// name. Only a repository with several services is asked which one: the branch
// does not carry it, so the PR has to.
func (p *Plan) hotfixService(in Input) ([]string, error) {
	services := in.Config.Services
	if len(services) <= 1 {
		if len(services) == 1 {
			p.Service = services[0]
		}
		return in.Args, nil
	}
	usage := fmt.Errorf("usage: gh mate start hotfix <service> <name in words> (services: %s)", strings.Join(services, ", "))
	if len(in.Args) < 2 || strings.TrimSpace(strings.Join(in.Args[1:], "")) == "" {
		return nil, usage
	}
	var ok bool
	if p.Service, ok = findService(services, in.Args[0]); !ok {
		return nil, fmt.Errorf("%q is not a service listed in .gh-mate; %w", in.Args[0], usage)
	}
	p.ServiceLabel = model.ServiceLabelPrefix + p.Service
	if len(p.ServiceLabel) > maxLabel {
		return nil, fmt.Errorf("the label %s would be longer than the %d characters GitHub takes; shorten the service name in .gh-mate", p.ServiceLabel, maxLabel)
	}
	return in.Args[1:], nil
}

func findService(services []string, name string) (string, bool) {
	for _, s := range services {
		if strings.EqualFold(s, name) {
			return s, true
		}
	}
	return "", false
}

// NextPatch sets the version a hotfix will get: the patch after the latest tag
// of its service. Without a tag there is none, and PreviousTag stays empty.
func (p *Plan) NextPatch(tags func(prefix string) ([]string, error)) error {
	prefix := ""
	if p.Service != "" {
		prefix = p.Service + "/"
	}
	names, err := tags(prefix)
	if err != nil {
		return fmt.Errorf("reading the tags: %w", err)
	}
	var current version.Version
	var found bool
	if p.OnLine {
		if current, found = version.LatestIn(prefix, p.Line, names); !found {
			return fmt.Errorf("there is no tag of the line %s (%s%s.*) to increment for this hotfix; a support branch is cut from the latest tag of its line", p.Line, prefix, p.Line)
		}
	} else if current, found = version.Latest(prefix, names); !found {
		return nil
	}
	if p.Version, err = current.Bump("patch"); err != nil {
		return err
	}
	p.PreviousTag = prefix + current.String()
	return nil
}
